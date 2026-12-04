package scan

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/wjayesh/spaceguard/internal/config"
	"github.com/wjayesh/spaceguard/internal/fsutil"
)

var personalIgnore = map[string]bool{
	"Applications": true, "Desktop": true, "Documents": true, "Downloads": true,
	"Library": true, "Movies": true, "Music": true, "Pictures": true, "Public": true,
	"OrbStack": true,
}

// ScanDarkMatter finds large directories (>= DarkMatterMinMB) inside ScanRoots (non-repo folders,
// extra clones, trace dumps) and top-level ~ (loose agent folders like trace-upload-*, bench-traces)
// that were NOT already explained by known deterministic detectors.
func ScanDarkMatter(cfg config.Config, claimed map[string]bool, knownWorktrees []WorktreeInfo) []DarkMatterItem {
	wtPaths := map[string]bool{}
	for _, wt := range knownWorktrees {
		wtPaths[wt.Path] = true
	}
	ignored := map[string]bool{}
	for _, ip := range cfg.IgnorePaths {
		if abs, err := filepath.Abs(ip); err == nil {
			ignored[abs] = true
		}
		ignored[filepath.Clean(ip)] = true
	}

	minBytes := cfg.DarkMatterMinMB << 20
	if minBytes <= 0 {
		minBytes = 500 << 20
	}

	var items []DarkMatterItem

	// 1. Non-git or unclaimed sibling folders inside ScanRoots (e.g. eval-traces-dump)
	for _, root := range cfg.ScanRoots {
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			p := filepath.Join(root, e.Name())
			if claimed[p] || wtPaths[p] || ignored[p] {
				continue
			}
			u := fsutil.MeasureDir(p)
			if u.PhysicalBytes >= minBytes {
				items = append(items, DarkMatterItem{
					Path:          p,
					LogicalBytes:  u.LogicalBytes,
					PhysicalBytes: u.PhysicalBytes,
					FileCount:     u.FileCount,
					AgeDays:       daysSince(u.NewestModTime),
					BirthCert:     fsutil.ReadBirthCert(p),
					Reason:        "Unclassified large directory inside dev root (not a registered git repo or worktree)",
				})
			}
		}
	}

	// 2. Loose non-personal directories directly inside ~ (e.g. ~/trace-upload-*, ~/bench-traces, ~/eval-artifacts)
	home := config.HomeDir()
	scanRootSet := map[string]bool{}
	for _, r := range cfg.ScanRoots {
		scanRootSet[r] = true
	}
	if entries, err := os.ReadDir(home); err == nil {
		for _, e := range entries {
			if !e.IsDir() || strings.HasPrefix(e.Name(), ".") || personalIgnore[e.Name()] {
				continue
			}
			p := filepath.Join(home, e.Name())
			if claimed[p] || scanRootSet[p] || wtPaths[p] || ignored[p] {
				continue
			}
			// Skip personal media dirs with spaces unless they look like agent/eval artifacts
			lower := strings.ToLower(e.Name())
			looksPersonal := strings.Contains(lower, "camera") || strings.Contains(lower, "screen studio") || strings.Contains(lower, "photos")
			if looksPersonal {
				continue
			}
			u := fsutil.MeasureDir(p)
			if u.PhysicalBytes >= minBytes {
				items = append(items, DarkMatterItem{
					Path:          p,
					LogicalBytes:  u.LogicalBytes,
					PhysicalBytes: u.PhysicalBytes,
					FileCount:     u.FileCount,
					AgeDays:       daysSince(u.NewestModTime),
					BirthCert:     fsutil.ReadBirthCert(p),
					Reason:        "Unclassified loose directory in $HOME",
				})
			}
		}
	}

	sort.Slice(items, func(i, j int) bool {
		return items[i].PhysicalBytes > items[j].PhysicalBytes
	})
	return items
}
