//go:build darwin

package fsutil

/*
#include <stdlib.h>
#include <sys/clonefile.h>
#include <sys/xattr.h>
#include <errno.h>

static int sg_clonefile(const char *src, const char *dst) {
    if (clonefile(src, dst, 0) != 0) {
        return errno;
    }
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
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

const (
	// UF_COMPRESSED in macOS <sys/stat.h> indicates transparent APFS/HFS+ compression.
	UFCompressed uint32 = 0x00000020
)

type DiskStats struct {
	Path       string  `json:"path"`
	TotalBytes uint64  `json:"total_bytes"`
	UsedBytes  uint64  `json:"used_bytes"`
	AvailBytes uint64  `json:"avail_bytes"`
	UsedPct    float64 `json:"used_pct"`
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
		Path:       path,
		TotalBytes: total,
		UsedBytes:  used,
		AvailBytes: avail,
		UsedPct:    pct,
	}, nil
}

type FileStat struct {
	LogicalBytes  int64
	PhysicalBytes int64
	Device        int32
	Inode         uint64
	Nlink         uint16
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

// HasActiveProcess returns true if any running process currently has an open handle or cwd under dir.
// Uses `lsof +d` / `+D` safely with a short check; falls back conservatively if needed.
func HasActiveProcess(dir string) (bool, []string) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return false, nil
	}
	// Fast check: `lsof -F pc +d <dir>` checks immediate open files/cwd without deep crawl.
	cmd := exec.Command("lsof", "-F", "pc", "+d", abs)
	out, err := cmd.Output()
	if err != nil && len(out) == 0 {
		return false, nil
	}
	var procs []string
	seen := map[string]bool{}
	for _, line := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(line, "c") {
			name := strings.TrimPrefix(line, "c")
			if name != "" && name != "lsof" && name != "spaceguard" && !seen[name] {
				seen[name] = true
				procs = append(procs, name)
			}
		}
	}
	return len(procs) > 0, procs
}

// HasOpenFile returns true if any process has the exact file open.
func HasOpenFile(path string) bool {
	cmd := exec.Command("lsof", "-F", "p", "--", path)
	out, _ := cmd.Output()
	return len(strings.TrimSpace(string(out))) > 0
}
