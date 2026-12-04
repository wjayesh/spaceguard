package ops

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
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
	SkippedActive    int                   `json:"skipped_active"`
	Errors           int                   `json:"errors"`
	EstimatedSave    int64                 `json:"estimated_save_bytes"`
	FreeSpaceDelta   fsutil.FreeSpaceDelta `json:"free_space_delta"`
	SampleDuplicates []string              `json:"sample_duplicates,omitempty"`
}

type fileCand struct {
	path   string
	size   int64
	phys   int64
	dev    int32
	ino    uint64
	mtime  time.Time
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

	for _, root := range opts.Paths {
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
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
			ext := strings.ToLower(filepath.Ext(d.Name()))
			if ext == ".sqlite" || ext == ".sqlite-wal" || ext == ".sqlite-shm" || ext == ".db" {
				return nil
			}

			fst, fi, err := fsutil.StatFile(p)
			if err != nil || !fi.Mode().IsRegular() {
				return nil
			}
			res.ScannedFiles++
			if fst.LogicalBytes < opts.MinBytes || fst.Nlink > 1 {
				return nil
			}
			if fi.ModTime().After(cutoff) {
				return nil
			}
			k := sizeKey{dev: fst.Device, size: fst.LogicalBytes}
			bySize[k] = append(bySize[k], fileCand{
				path:  p,
				size:  fst.LogicalBytes,
				phys:  fst.PhysicalBytes,
				dev:   fst.Device,
				ino:   fst.Inode,
				mtime: fi.ModTime(),
			})
			return nil
		})
	}

	// Hash only colliding size groups
	for _, group := range bySize {
		if len(group) < 2 {
			continue
		}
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
			res.DuplicateGroups++
			canonical := dupes[0]
			for _, dup := range dupes[1:] {
				if dup.ino == canonical.ino {
					continue
				}
				res.EstimatedSave += dup.phys
				if len(res.SampleDuplicates) < 12 {
					res.SampleDuplicates = append(res.SampleDuplicates, fmt.Sprintf("%s == %s (%s)", dup.path, canonical.path, fsutil.HumanBytes(dup.size)))
				}
				if !opts.Apply {
					res.FilesDeduped++
					continue
				}
				if fsutil.HasOpenFile(dup.path) || fsutil.HasOpenFile(canonical.path) {
					res.SkippedActive++
					continue
				}
				if err := replaceWithClone(canonical.path, dup.path, dup.mtime); err != nil {
					res.Errors++
					continue
				}
				res.FilesDeduped++
			}
		}
	}

	after, _ := fsutil.GetDiskStats("/")
	res.FreeSpaceDelta = fsutil.MeasureDelta(before, after)
	return res, nil
}

func replaceWithClone(canonical, target string, origMtime time.Time) error {
	dir := filepath.Dir(target)
	tmp := filepath.Join(dir, fmt.Sprintf(".spaceguard-clone-%d-%s", os.Getpid(), filepath.Base(target)))
	_ = os.Remove(tmp)

	if err := fsutil.CloneFile(canonical, tmp); err != nil {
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
