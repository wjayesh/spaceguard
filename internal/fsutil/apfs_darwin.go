//go:build darwin

package fsutil

/*
#cgo LDFLAGS: -framework CoreFoundation
#include <stdlib.h>
#include <fcntl.h>
#include <unistd.h>
#include <sys/clonefile.h>
#include <sys/attr.h>
#include <sys/xattr.h>
#include <errno.h>
#include <CoreFoundation/CoreFoundation.h>

static long long sg_purgeable_bytes(const char *path) {
    CFURLRef url = CFURLCreateFromFileSystemRepresentation(
        NULL, (const UInt8 *)path, (CFIndex)strlen(path), true);
    if (!url) {
        return 0;
    }
    CFNumberRef avail = NULL;
    CFNumberRef important = NULL;
    CFErrorRef err = NULL;
    long long a = 0, imp = 0;

    if (CFURLCopyResourcePropertyForKey(url, kCFURLVolumeAvailableCapacityKey, &avail, &err) && avail) {
        CFNumberGetValue(avail, kCFNumberLongLongType, &a);
        CFRelease(avail);
    }
    if (err) {
        CFRelease(err);
        err = NULL;
    }
    if (CFURLCopyResourcePropertyForKey(url, kCFURLVolumeAvailableCapacityForImportantUsageKey, &important, &err) && important) {
        CFNumberGetValue(important, kCFNumberLongLongType, &imp);
        CFRelease(important);
    }
    if (err) {
        CFRelease(err);
    }
    CFRelease(url);
    if (imp > a && a >= 0) {
        return imp - a;
    }
    return 0;
}

static int sg_clonefile(const char *src, const char *dst) {
    if (clonefile(src, dst, 0) != 0) {
        return errno;
    }
    return 0;
}

// Compressed files can reject F_LOG2PHYS_EXT even on APFS.
static uint64_t sg_clone_id(const char *path) {
    struct attrlist attrs = {
        .bitmapcount = ATTR_BIT_MAP_COUNT,
        .commonattr = ATTR_CMN_RETURNED_ATTRS,
        .forkattr = ATTR_CMNEXT_CLONEID
    };
    struct __attribute__((packed)) {
        uint32_t length;
        attribute_set_t returned;
        uint64_t id;
    } result = {0};
    if (getattrlist(path, &attrs, &result, sizeof(result),
                    FSOPT_ATTR_CMN_EXTENDED | FSOPT_NOFOLLOW) != 0 ||
        !(result.returned.forkattr & ATTR_CMNEXT_CLONEID)) {
        return 0;
    }
    return result.id;
}

static int sg_file_extents(const char *path, off_t size, off_t *out_start, off_t *out_end) {
    int fd = open(path, O_RDONLY);
    if (fd < 0) {
        return errno;
    }
    struct log2phys l2p;
    l2p.l2p_flags = 0;
    l2p.l2p_contigbytes = 4096;
    l2p.l2p_devoffset = 0;
    if (fcntl(fd, F_LOG2PHYS_EXT, &l2p) != 0) {
        int e = errno;
        close(fd);
        return e;
    }
    *out_start = l2p.l2p_devoffset;

    if (size > 4096) {
        l2p.l2p_flags = 0;
        l2p.l2p_contigbytes = 4096;
        l2p.l2p_devoffset = size - 4096;
        if (fcntl(fd, F_LOG2PHYS_EXT, &l2p) != 0) {
            int e = errno;
            close(fd);
            return e;
        }
        *out_end = l2p.l2p_devoffset;
    } else {
        *out_end = *out_start;
    }
    close(fd);
    return 0;
}

static ssize_t sg_getxattr(const char *path, const char *name, void *val, size_t size) {
    return getxattr(path, name, val, size, 0, 0);
}

static int sg_setxattr(const char *path, const char *name, const void *val, size_t size) {
    if (setxattr(path, name, val, size, 0, 0) != 0) {
        return errno;
    }
    return 0;
}
*/
import "C"

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const (
	// UF_COMPRESSED in macOS <sys/stat.h> indicates transparent APFS/HFS+ compression.
	UFCompressed uint32 = 0x00000020
)

type DiskStats struct {
	Path           string  `json:"path"`
	TotalBytes     uint64  `json:"total_bytes"`
	UsedBytes      uint64  `json:"used_bytes"`
	AvailBytes     uint64  `json:"avail_bytes"`
	PurgeableBytes uint64  `json:"purgeable_bytes,omitempty"`
	UsedPct        float64 `json:"used_pct"`
}

// GetPurgeableBytes returns APFS purgeable capacity for the volume containing path
// (kCFURLVolumeAvailableCapacityForImportantUsageKey minus kCFURLVolumeAvailableCapacityKey).
func GetPurgeableBytes(path string) uint64 {
	cPath := C.CString(path)
	defer C.free(unsafe.Pointer(cPath))
	v := C.sg_purgeable_bytes(cPath)
	if v <= 0 {
		return 0
	}
	return uint64(v)
}

func GetDiskStats(path string) (DiskStats, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return DiskStats{}, err
	}
	bsize := uint64(st.Bsize)
	total := st.Blocks * bsize
	avail := st.Bavail * bsize
	used := uint64(0)
	if total > st.Bfree*bsize {
		used = total - st.Bfree*bsize
	}
	pct := 0.0
	if total > 0 {
		pct = float64(total-avail) / float64(total) * 100.0
	}
	return DiskStats{
		Path:           path,
		TotalBytes:     total,
		UsedBytes:      used,
		AvailBytes:     avail,
		PurgeableBytes: GetPurgeableBytes(path),
		UsedPct:        pct,
	}, nil
}

type FileStat struct {
	LogicalBytes  int64
	PhysicalBytes int64
	Device        int32
	Inode         uint64
	Nlink         uint16
	Uid           uint32
	Gid           uint32
	Compressed    bool
	Mode          os.FileMode
}

func StatFile(path string) (FileStat, os.FileInfo, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return FileStat{}, nil, err
	}
	raw, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return FileStat{LogicalBytes: fi.Size(), PhysicalBytes: fi.Size(), Mode: fi.Mode()}, fi, nil
	}
	return FileStat{
		LogicalBytes:  raw.Size,
		PhysicalBytes: raw.Blocks * 512,
		Device:        raw.Dev,
		Inode:         raw.Ino,
		Nlink:         raw.Nlink,
		Uid:           raw.Uid,
		Gid:           raw.Gid,
		Compressed:    (raw.Flags & UFCompressed) != 0,
		Mode:          fi.Mode(),
	}, fi, nil
}

// CloneFile creates an APFS Copy-on-Write clone of src at dst.
// Both paths must reside on the same APFS volume.
func CloneFile(src, dst string) error {
	cSrc := C.CString(src)
	defer C.free(unsafe.Pointer(cSrc))
	cDst := C.CString(dst)
	defer C.free(unsafe.Pointer(cDst))

	if rc := C.sg_clonefile(cSrc, cDst); rc != 0 {
		return syscall.Errno(rc)
	}
	return nil
}

// CloneID returns zero when the filesystem cannot identify a clone family.
func CloneID(path string) uint64 {
	cPath := C.CString(path)
	defer C.free(unsafe.Pointer(cPath))
	return uint64(C.sg_clone_id(cPath))
}

// FileExtentKey returns the physical device byte offsets of the first and last 4 KiB
// blocks of a file on APFS via F_LOG2PHYS_EXT. Two APFS clones of the same file have
// different inodes but identical non-zero (start, end) physical offsets.
func FileExtentKey(path string, size int64) (int64, int64, bool) {
	if size <= 0 {
		return 0, 0, false
	}
	cPath := C.CString(path)
	defer C.free(unsafe.Pointer(cPath))

	var startOff, endOff C.off_t
	if rc := C.sg_file_extents(cPath, C.off_t(size), &startOff, &endOff); rc != 0 {
		return 0, 0, false
	}
	if startOff <= 0 || endOff <= 0 {
		return 0, 0, false
	}
	return int64(startOff), int64(endOff), true
}

func GetXattr(path, name string) (string, bool) {
	cPath := C.CString(path)
	defer C.free(unsafe.Pointer(cPath))
	cName := C.CString(name)
	defer C.free(unsafe.Pointer(cName))

	sz := C.sg_getxattr(cPath, cName, nil, 0)
	if sz <= 0 {
		return "", false
	}
	buf := make([]byte, int(sz))
	got := C.sg_getxattr(cPath, cName, unsafe.Pointer(&buf[0]), C.size_t(len(buf)))
	if got <= 0 {
		return "", false
	}
	return string(buf[:int(got)]), true
}

func SetXattr(path, name, value string) error {
	cPath := C.CString(path)
	defer C.free(unsafe.Pointer(cPath))
	cName := C.CString(name)
	defer C.free(unsafe.Pointer(cName))

	var ptr unsafe.Pointer
	if len(value) > 0 {
		b := []byte(value)
		ptr = unsafe.Pointer(&b[0])
	}
	if rc := C.sg_setxattr(cPath, cName, ptr, C.size_t(len(value))); rc != 0 {
		return fmt.Errorf("setxattr %s on %s: %w", name, path, syscall.Errno(rc))
	}
	return nil
}

// BirthCert stores lightweight provenance stamped onto directories via macOS xattr.
type BirthCert struct {
	Actor   string `json:"actor,omitempty"`
	Repo    string `json:"repo,omitempty"`
	Branch  string `json:"branch,omitempty"`
	Created string `json:"created,omitempty"`
}

const (
	XattrActor   = "com.spaceguard.actor"
	XattrRepo    = "com.spaceguard.repo"
	XattrBranch  = "com.spaceguard.branch"
	XattrCreated = "com.spaceguard.created"
)

func ReadBirthCert(dir string) *BirthCert {
	actor, ok1 := GetXattr(dir, XattrActor)
	repo, ok2 := GetXattr(dir, XattrRepo)
	branch, ok3 := GetXattr(dir, XattrBranch)
	created, ok4 := GetXattr(dir, XattrCreated)
	if !ok1 && !ok2 && !ok3 && !ok4 {
		return nil
	}
	return &BirthCert{Actor: actor, Repo: repo, Branch: branch, Created: created}
}

func WriteBirthCert(dir string, cert BirthCert) error {
	if cert.Actor != "" {
		if err := SetXattr(dir, XattrActor, cert.Actor); err != nil {
			return err
		}
	}
	if cert.Repo != "" {
		if err := SetXattr(dir, XattrRepo, cert.Repo); err != nil {
			return err
		}
	}
	if cert.Branch != "" {
		if err := SetXattr(dir, XattrBranch, cert.Branch); err != nil {
			return err
		}
	}
	if cert.Created != "" {
		if err := SetXattr(dir, XattrCreated, cert.Created); err != nil {
			return err
		}
	}
	return nil
}

// HasActiveProcess returns true if any running process currently has an open handle or cwd
// at or anywhere beneath dir (recursive prefix match via a single fast `lsof -n -P` snapshot).
func HasActiveProcess(dir string) (bool, []string) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return false, nil
	}
	abs = filepath.Clean(abs)
	prefix := abs + string(os.PathSeparator)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "lsof", "-n", "-P", "-w", "-F", "cn").Output()
	if err != nil && len(out) == 0 {
		return false, nil
	}
	var (
		procs   []string
		seen    = map[string]bool{}
		curProc string
	)
	for _, line := range strings.Split(string(out), "\n") {
		if len(line) < 2 {
			continue
		}
		switch line[0] {
		case 'c':
			curProc = line[1:]
		case 'n':
			if line[1] != '/' {
				continue
			}
			p := filepath.Clean(line[1:])
			if p == abs || strings.HasPrefix(p, prefix) {
				if curProc != "" && curProc != "lsof" && curProc != "spaceguard" && !seen[curProc] {
					seen[curProc] = true
					procs = append(procs, curProc)
				}
			}
		}
	}
	return len(procs) > 0, procs
}

// HasOpenFile returns true if any process has the exact file open.
func HasOpenFile(path string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "lsof", "-n", "-P", "-w", "-F", "p", "--", path)
	out, _ := cmd.Output()
	return len(strings.TrimSpace(string(out))) > 0
}

// SnapshotOpenFiles runs `lsof` once and returns a set of all currently open file paths.
// Bulk operations (dedupe, compress) call this once instead of spawning lsof per file.
func SnapshotOpenFiles() map[string]bool {
	openSet := map[string]bool{}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, "lsof", "-n", "-P", "-w", "-F", "n").Output()
	for _, line := range strings.Split(string(out), "\n") {
		if len(line) > 1 && line[0] == 'n' && line[1] == '/' {
			openSet[filepath.Clean(line[1:])] = true
		}
	}
	return openSet
}
