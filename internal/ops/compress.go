package ops

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/wjayesh/spaceguard/internal/fsutil"
)

var compressibleExts = map[string]bool{
	".jsonl": true, ".json": true, ".log": true, ".txt": true,
	".csv": true, ".tsv": true, ".ndjson": true, ".md": true, ".xml": true,
}

type CompressOptions struct {
	Paths    []string
	ColdDays int
	MinBytes int64
	Apply    bool
}

type CompressResult struct {
	Apply             bool                  `json:"apply"`
	CandidateFiles    int                   `json:"candidate_files"`
	CompressedFiles   int                   `json:"compressed_files"`
	AlreadyCompressed int                   `json:"already_compressed"`
	SkippedActive     int                   `json:"skipped_active"`
	Errors            int                   `json:"errors"`
	BeforePhysBytes   int64                 `json:"before_physical_bytes"`
	AfterPhysBytes    int64                 `json:"after_physical_bytes"`
	SavedPhysBytes    int64                 `json:"saved_physical_bytes"`
	FreeSpaceDelta    fsutil.FreeSpaceDelta `json:"free_space_delta"`
}

func Compress(opts CompressOptions) (CompressResult, error) {
	if opts.ColdDays <= 0 {
		opts.ColdDays = 7
	}
	if opts.MinBytes <= 0 {
		opts.MinBytes = 256 << 10 // 256 KiB
	}
	cutoff := time.Now().Add(-time.Duration(opts.ColdDays) * 24 * time.Hour)
	before, _ := fsutil.GetDiskStats("/")
	res := CompressResult{Apply: opts.Apply}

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

	for _, root := range opts.Paths {
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				if d.Name() == ".git" || d.Name() == "node_modules" || d.Name() == ".venv" {
					return filepath.SkipDir
				}
				return nil
			}
			if d.Type()&os.ModeSymlink != 0 {
				return nil
			}
			ext := strings.ToLower(filepath.Ext(d.Name()))
			if !compressibleExts[ext] {
				return nil
			}

			fst, fi, err := fsutil.StatFile(p)
			if err != nil || !fi.Mode().IsRegular() {
				return nil
			}
			if fst.Compressed {
				res.AlreadyCompressed++
				return nil
			}
			if fst.LogicalBytes < opts.MinBytes || fst.Nlink > 1 {
				return nil
			}
			if fi.ModTime().After(cutoff) {
				return nil
			}

			res.CandidateFiles++
			res.BeforePhysBytes += fst.PhysicalBytes

			if !opts.Apply {
				// Conservative estimate: text logs typically compress ~75-85% via APFS transparent compression
				estAfter := fst.PhysicalBytes / 4
				res.AfterPhysBytes += estAfter
				res.SavedPhysBytes += fst.PhysicalBytes - estAfter
				return nil
			}

			if isOpen(p) {
				res.SkippedActive++
				res.AfterPhysBytes += fst.PhysicalBytes
				return nil
			}

			newPhys, err := apfsCompressFile(p, fst.LogicalBytes, fst.PhysicalBytes, fi.ModTime())
			if err != nil {
				res.Errors++
				res.AfterPhysBytes += fst.PhysicalBytes
				return nil
			}
			res.AfterPhysBytes += newPhys
			if fst.PhysicalBytes > newPhys {
				res.CompressedFiles++
				res.SavedPhysBytes += fst.PhysicalBytes - newPhys
			}
			return nil
		})
	}

	after, _ := fsutil.GetDiskStats("/")
	res.FreeSpaceDelta = fsutil.MeasureDelta(before, after)
	return res, nil
}

func apfsCompressFile(path string, origLogical, origPhys int64, origMtime time.Time) (int64, error) {
	dir := filepath.Dir(path)
	tmp := filepath.Join(dir, fmt.Sprintf(".spaceguard-cmp-%d-%s", os.Getpid(), filepath.Base(path)))
	_ = os.Remove(tmp)

	// --noclone is required on APFS (especially macOS 27+) so ditto actually writes a
	// compressed copy instead of short-circuiting to an uncompressed clonefile().
	cmd := exec.Command("ditto", "--noclone", "--hfsCompression", path, tmp)
	if out, err := cmd.CombinedOutput(); err != nil {
		_ = os.Remove(tmp)
		return origPhys, fmt.Errorf("ditto failed: %v (%s)", err, strings.TrimSpace(string(out)))
	}

	newSt, _, err := fsutil.StatFile(tmp)
	if err != nil || newSt.LogicalBytes != origLogical {
		_ = os.Remove(tmp)
		return origPhys, fmt.Errorf("compressed verification mismatch for %s", path)
	}
	// Only swap if it genuinely shrank physical blocks
	if newSt.PhysicalBytes >= origPhys {
		_ = os.Remove(tmp)
		return origPhys, nil
	}
	// Re-stat the original right before replacing to avoid overwriting concurrent writes.
	curFi, err := os.Lstat(path)
	if err != nil || curFi.Size() != origLogical || !curFi.ModTime().Equal(origMtime) {
		_ = os.Remove(tmp)
		return origPhys, fmt.Errorf("source modified during compression: %s", path)
	}
	_ = os.Chtimes(tmp, origMtime, origMtime)
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return origPhys, err
	}
	return newSt.PhysicalBytes, nil
}
