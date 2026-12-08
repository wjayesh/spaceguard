package ops

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/wjayesh/spaceguard/internal/fsutil"
)

type DedupeOptions struct {
	Paths    []string
	MinBytes int64
	ColdMins int
	Apply    bool
}

type DedupeResult struct {
	Apply            bool                  `json:"apply"`
	ScannedFiles     int                   `json:"scanned_files"`
	DuplicateGroups  int                   `json:"duplicate_groups"`
	FilesDeduped     int                   `json:"files_deduped"`
	AlreadyCloned    int                   `json:"already_cloned,omitempty"`
	SkippedActive    int                   `json:"skipped_active"`
	Errors           int                   `json:"errors"`
	EstimatedSave    int64                 `json:"estimated_save_bytes"`
	FreeSpaceDelta   fsutil.FreeSpaceDelta `json:"free_space_delta"`
	SampleDuplicates []string              `json:"sample_duplicates,omitempty"`
}

type extentKey struct {
	start int64
	end   int64
	ok    bool
}

type fileCand struct {
	path  string
	size  int64
	phys  int64
	dev   int32
	ino   uint64
	uid   uint32
	gid   uint32
	mode  os.FileMode
	mtime time.Time
	ext   extentKey
}

func isExcludedMutableDB(name string) bool {
	lower := strings.ToLower(name)
	for _, suf := range []string{".sqlite", ".sqlite3", ".sqlite-wal", ".sqlite-shm", ".db", ".duckdb", ".duckdb.wal"} {
		if strings.HasSuffix(lower, suf) {
			return true
		}
	}
	return false
}

func Dedupe(opts DedupeOptions) (DedupeResult, error) {
	if opts.MinBytes <= 0 {
		opts.MinBytes = 1 << 20
	}
	if opts.ColdMins < 0 {
		opts.ColdMins = 10
	}
	cutoff := time.Now().Add(-time.Duration(opts.ColdMins) * time.Minute)
	before, _ := fsutil.GetDiskStats("/")

	type sizeKey struct {
		dev  int32
		size int64
	}
	bySize := map[sizeKey][]fileCand{}
	var res DedupeResult
	res.Apply = opts.Apply

	var (
		walkMu sync.Mutex
		subRoots []string
	)
	walkOne := func(start string) {
		var (
			localScanned int
			localBySize  = map[sizeKey][]fileCand{}
		)
		_ = filepath.WalkDir(start, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				name := d.Name()
				// Never touch git internals directly
				if name == ".git" {
					return filepath.SkipDir
				}
				return nil
			}
			if d.Type()&os.ModeSymlink != 0 {
				return nil
			}
			if isExcludedMutableDB(d.Name()) {
				return nil
			}

			fst, fi, err := fsutil.StatFile(p)
			if err != nil || !fi.Mode().IsRegular() {
				return nil
			}
			localScanned++
			if fst.LogicalBytes < opts.MinBytes || fst.Nlink > 1 {
				return nil
			}
			if fi.ModTime().After(cutoff) {
				return nil
			}
			k := sizeKey{dev: fst.Device, size: fst.LogicalBytes}
			localBySize[k] = append(localBySize[k], fileCand{
				path:  p,
				size:  fst.LogicalBytes,
				phys:  fst.PhysicalBytes,
				dev:   fst.Device,
				ino:   fst.Inode,
				uid:   fst.Uid,
				gid:   fst.Gid,
				mode:  fi.Mode().Perm(),
				mtime: fi.ModTime(),
			})
			return nil
		})
		walkMu.Lock()
		res.ScannedFiles += localScanned
		for k, v := range localBySize {
			bySize[k] = append(bySize[k], v...)
		}
		walkMu.Unlock()
	}

	// Fan out top-level subdirectories across workers so multi-million-file roots walk quickly.
	for _, root := range opts.Paths {
		entries, err := os.ReadDir(root)
		if err != nil {
			walkOne(root)
			continue
		}
		for _, e := range entries {
			if e.Type()&os.ModeSymlink != 0 {
				continue
			}
			p := filepath.Join(root, e.Name())
			if e.IsDir() {
				if e.Name() == ".git" {
					continue
				}
				subRoots = append(subRoots, p)
				continue
			}
			if isExcludedMutableDB(e.Name()) {
				continue
			}
			fst, fi, err := fsutil.StatFile(p)
			if err != nil || !fi.Mode().IsRegular() {
				continue
			}
			res.ScannedFiles++
			if fst.LogicalBytes < opts.MinBytes || fst.Nlink > 1 || fi.ModTime().After(cutoff) {
				continue
			}
			k := sizeKey{dev: fst.Device, size: fst.LogicalBytes}
			bySize[k] = append(bySize[k], fileCand{
				path:  p,
				size:  fst.LogicalBytes,
				phys:  fst.PhysicalBytes,
				dev:   fst.Device,
				ino:   fst.Inode,
				uid:   fst.Uid,
				gid:   fst.Gid,
				mode:  fi.Mode().Perm(),
				mtime: fi.ModTime(),
			})
		}
	}
	if len(subRoots) > 0 {
		workers := runtime.NumCPU()
		if workers > 8 {
			workers = 8
		}
		if len(subRoots) < workers {
			workers = len(subRoots)
		}
		ch := make(chan string, len(subRoots))
		for _, sr := range subRoots {
			ch <- sr
		}
		close(ch)
		var wg sync.WaitGroup
		for i := 0; i < workers; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for sr := range ch {
					walkOne(sr)
				}
			}()
		}
		wg.Wait()
	}

	// Snapshot open files lazily (at most once) instead of spawning lsof per file.
	var (
		openFilesLoaded bool
		openFiles       map[string]bool
	)
	isOpen := func(p string) bool {
		if !openFilesLoaded {
			openFiles = fsutil.SnapshotOpenFiles()
			openFilesLoaded = true
		}
		return openFiles[filepath.Clean(p)]
	}

	// Hash only colliding size groups, skipping files that already share APFS extents.
	for _, group := range bySize {
		if len(group) < 2 {
			continue
		}

		// Query APFS physical extent offsets first so already-cloned groups need zero hashing.
		distinctExtents := map[extentKey]int{}
		allHaveExtents := true
		for i := range group {
			sOff, eOff, ok := fsutil.FileExtentKey(group[i].path, group[i].size)
			group[i].ext = extentKey{start: sOff, end: eOff, ok: ok}
			if ok {
				distinctExtents[group[i].ext]++
			} else {
				allHaveExtents = false
			}
		}
		if allHaveExtents && len(distinctExtents) == 1 {
			// Every file in this size group already shares start/end APFS extents (nothing to clone).
			res.AlreadyCloned += len(group) - 1
			continue
		}

		// Always SHA-256 every candidate when distinct extents exist: an interior CoW edit to a
		// clone leaves start/end extents unchanged, so we must never inherit another file's hash.
		byHash := map[string][]fileCand{}
		for _, c := range group {
			h, err := sha256File(c.path)
			if err != nil {
				res.Errors++
				continue
			}
			byHash[h] = append(byHash[h], c)
		}

		for _, dupes := range byHash {
			if len(dupes) < 2 {
				continue
			}
			canonical := dupes[0]
			for _, c := range dupes {
				if c.ext.ok {
					canonical = c
					break
				}
			}

			countedExtents := map[extentKey]bool{}
			if canonical.ext.ok {
				countedExtents[canonical.ext] = true
			}

			groupHadUncloned := false
			for _, dup := range dupes {
				if dup.path == canonical.path {
					continue
				}
				if dup.ino == canonical.ino || (canonical.ext.ok && dup.ext.ok && dup.ext == canonical.ext) {
					res.AlreadyCloned++
					continue
				}
				// Never alter file ownership across different users/groups.
				if dup.uid != canonical.uid || dup.gid != canonical.gid {
					continue
				}
				groupHadUncloned = true
				// Count physical savings once per distinct non-canonical extent cluster.
				if !dup.ext.ok || !countedExtents[dup.ext] {
					res.EstimatedSave += dup.phys
					if dup.ext.ok {
						countedExtents[dup.ext] = true
					}
				}
				if len(res.SampleDuplicates) < 12 {
					res.SampleDuplicates = append(res.SampleDuplicates, fmt.Sprintf("%s == %s (%s)", dup.path, canonical.path, fsutil.HumanBytes(dup.size)))
				}
				if !opts.Apply {
					res.FilesDeduped++
					continue
				}
				if isOpen(dup.path) || isOpen(canonical.path) {
					res.SkippedActive++
					continue
				}
				// Re-check size and mtime on BOTH dup and canonical right before cloning.
				fiDup, errD := os.Lstat(dup.path)
				fiCan, errC := os.Lstat(canonical.path)
				if errD != nil || errC != nil ||
					fiDup.Size() != dup.size || !fiDup.ModTime().Equal(dup.mtime) ||
					fiCan.Size() != canonical.size || !fiCan.ModTime().Equal(canonical.mtime) {
					res.SkippedActive++
					continue
				}
				if err := replaceWithClone(canonical.path, dup.path, dup.mode, dup.mtime); err != nil {
					res.Errors++
					continue
				}
				res.FilesDeduped++
			}
			if groupHadUncloned {
				res.DuplicateGroups++
			}
		}
	}

	after, _ := fsutil.GetDiskStats("/")
	res.FreeSpaceDelta = fsutil.MeasureDelta(before, after)
	return res, nil
}

func replaceWithClone(canonical, target string, origMode os.FileMode, origMtime time.Time) error {
	dir := filepath.Dir(target)
	tmp := filepath.Join(dir, fmt.Sprintf(".spaceguard-clone-%d-%s", os.Getpid(), filepath.Base(target)))
	_ = os.Remove(tmp)

	if err := fsutil.CloneFile(canonical, tmp); err != nil {
		return err
	}
	if err := os.Chmod(tmp, origMode); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	_ = os.Chtimes(tmp, origMtime, origMtime)
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func sha256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
