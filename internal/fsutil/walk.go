package fsutil

import (
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"time"
)

type DirUsage struct {
	LogicalBytes  int64     `json:"logical_bytes"`
	PhysicalBytes int64     `json:"physical_bytes"`
	FileCount     int       `json:"file_count"`
	NewestModTime time.Time `json:"newest_mod_time"`
}

var (
	dirCacheMu sync.RWMutex
	dirCache   = map[string]DirUsage{}
)

// ClearDirCache resets the in-process measurement cache (useful between scans).
func ClearDirCache() {
	dirCacheMu.Lock()
	dirCache = map[string]DirUsage{}
	dirCacheMu.Unlock()
}

// MeasureDir walks a directory tree concurrently without following symlinks and computes
// both logical bytes (st_size) and physical allocated bytes (st_blocks * 512).
// Results are cached in-process so overlapping detectors never walk the same tree twice.
func MeasureDir(root string) DirUsage {
	clean := filepath.Clean(root)
	dirCacheMu.RLock()
	if cached, ok := dirCache[clean]; ok {
		dirCacheMu.RUnlock()
		return cached
	}
	dirCacheMu.RUnlock()

	u := measureDirParallel(clean)

	dirCacheMu.Lock()
	dirCache[clean] = u
	dirCacheMu.Unlock()
	return u
}

func measureDirParallel(root string) DirUsage {
	entries, err := os.ReadDir(root)
	if err != nil {
		return DirUsage{}
	}

	var (
		mu      sync.Mutex
		total   DirUsage
		seenIno sync.Map
		subDirs []string
	)

	// Process immediate files & collect subdirs
	for _, e := range entries {
		if e.Type()&os.ModeSymlink != 0 {
			continue
		}
		p := filepath.Join(root, e.Name())
		if e.IsDir() {
			subDirs = append(subDirs, p)
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		addFileStat(&total, &seenIno, info)
	}

	if len(subDirs) == 0 {
		return total
	}

	workers := runtime.NumCPU()
	if workers > 8 {
		workers = 8
	}
	if len(subDirs) < workers {
		workers = len(subDirs)
	}

	ch := make(chan string, len(subDirs))
	for _, sd := range subDirs {
		ch <- sd
	}
	close(ch)

	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var local DirUsage
			for sd := range ch {
				walkRecursive(sd, &local, &seenIno)
			}
			mu.Lock()
			total.LogicalBytes += local.LogicalBytes
			total.PhysicalBytes += local.PhysicalBytes
			total.FileCount += local.FileCount
			if local.NewestModTime.After(total.NewestModTime) {
				total.NewestModTime = local.NewestModTime
			}
			mu.Unlock()
		}()
	}
	wg.Wait()
	return total
}

func walkRecursive(dir string, u *DirUsage, seenIno *sync.Map) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.Type()&os.ModeSymlink != 0 {
			continue
		}
		p := filepath.Join(dir, e.Name())
		if e.IsDir() {
			walkRecursive(p, u, seenIno)
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		addFileStat(u, seenIno, info)
	}
}

func addFileStat(u *DirUsage, seenIno *sync.Map, info os.FileInfo) {
	if info.ModTime().After(u.NewestModTime) {
		u.NewestModTime = info.ModTime()
	}
	u.FileCount++
	raw, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		u.LogicalBytes += info.Size()
		u.PhysicalBytes += info.Size()
		return
	}
	if raw.Nlink > 1 {
		if _, loaded := seenIno.LoadOrStore(raw.Ino, struct{}{}); loaded {
			return
		}
	}
	u.LogicalBytes += raw.Size
	u.PhysicalBytes += raw.Blocks * 512
}

// QuickDirModTime checks the directory and immediate children mtime without full recursive walk.
func QuickDirModTime(dir string) time.Time {
	var newest time.Time
	if st, err := os.Stat(dir); err == nil {
		newest = st.ModTime()
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return newest
	}
	for _, e := range entries {
		if info, err := e.Info(); err == nil && info.ModTime().After(newest) {
			newest = info.ModTime()
		}
	}
	return newest
}
