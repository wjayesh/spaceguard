package ops

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/wjayesh/spaceguard/internal/config"
	"github.com/wjayesh/spaceguard/internal/fsutil"
	"github.com/wjayesh/spaceguard/internal/scan"
)

var freezeDryTargets = []string{
	"node_modules", ".venv", "venv", ".tox", ".nox", ".mypy_cache", ".next", ".pytest_cache", ".ruff_cache",
}

type FreezeDryOptions struct {
	WorktreePath string // optional: target one specific worktree; empty = scan all eligible idle worktrees
	IdleDays     int
	Apply        bool
}

type FreezeDryEntry struct {
	Worktree      string   `json:"worktree"`
	Branch        string   `json:"branch"`
	IdleDays      int      `json:"idle_days"`
	RemovedDirs   []string `json:"removed_dirs"`
	ReclaimedEst  int64    `json:"reclaimed_est_bytes"`
	SkippedReason string   `json:"skipped_reason,omitempty"`
}

type FreezeDryResult struct {
	Apply          bool                  `json:"apply"`
	Entries        []FreezeDryEntry      `json:"entries"`
	TotalEstBytes  int64                 `json:"total_est_bytes"`
	FreeSpaceDelta fsutil.FreeSpaceDelta `json:"free_space_delta"`
}

func FreezeDry(cfg config.Config, opts FreezeDryOptions) (FreezeDryResult, error) {
	if opts.IdleDays <= 0 {
		opts.IdleDays = cfg.FreezeDryDays
	}
	before, _ := fsutil.GetDiskStats("/")
	res := FreezeDryResult{Apply: opts.Apply}

	var candidates []scan.WorktreeInfo
	if opts.WorktreePath != "" {
		// Verify it is actually a secondary worktree (.git is a FILE, not a directory!)
		gitFile := filepath.Join(opts.WorktreePath, ".git")
		st, err := os.Stat(gitFile)
		if err != nil {
			return res, fmt.Errorf("%s is not a git checkout", opts.WorktreePath)
		}
		if st.IsDir() {
			return res, fmt.Errorf("refusing to freeze-dry main repository %s (only secondary worktrees are eligible)", opts.WorktreePath)
		}
		u := fsutil.MeasureDir(opts.WorktreePath)
		candidates = append(candidates, scan.WorktreeInfo{
			Path:               opts.WorktreePath,
			IdleDays:           opts.IdleDays,
			EnvDirs:            existingEnvDirs(opts.WorktreePath),
			EnvBytes:           sumEnvBytes(opts.WorktreePath),
			Branch:             "(targeted)",
			TotalPhysicalBytes: u.PhysicalBytes,
		})
	} else {
		repos := scan.DiscoverMainRepos(cfg.ScanRoots)
		_, wts, _ := scan.ScanGitRepos(repos, opts.IdleDays)
		for _, wt := range wts {
			if wt.FreezeDryEligible && wt.EnvBytes > 0 {
				candidates = append(candidates, wt)
			}
		}
	}

	for _, wt := range candidates {
		entry := FreezeDryEntry{
			Worktree: wt.Path,
			Branch:   wt.Branch,
			IdleDays: wt.IdleDays,
		}
		if active, procs := fsutil.HasActiveProcess(wt.Path); active {
			entry.SkippedReason = fmt.Sprintf("active processes inside worktree: %v", procs)
			res.Entries = append(res.Entries, entry)
			continue
		}
		for _, envName := range freezeDryTargets {
			ep := filepath.Join(wt.Path, envName)
			st, err := os.Lstat(ep)
			if err != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
				continue
			}
			u := fsutil.MeasureDir(ep)
			if opts.Apply {
				if err := os.RemoveAll(ep); err != nil {
					entry.SkippedReason = fmt.Sprintf("failed removing %s: %v", envName, err)
					continue
				}
			}
			entry.RemovedDirs = append(entry.RemovedDirs, envName)
			entry.ReclaimedEst += u.PhysicalBytes
			res.TotalEstBytes += u.PhysicalBytes
		}
		if len(entry.RemovedDirs) > 0 || entry.SkippedReason != "" {
			res.Entries = append(res.Entries, entry)
		}
	}

	after, _ := fsutil.GetDiskStats("/")
	res.FreeSpaceDelta = fsutil.MeasureDelta(before, after)
	return res, nil
}

func existingEnvDirs(dir string) []string {
	var out []string
	for _, n := range freezeDryTargets {
		if st, err := os.Lstat(filepath.Join(dir, n)); err == nil && st.IsDir() && st.Mode()&os.ModeSymlink == 0 {
			out = append(out, n)
		}
	}
	return out
}

func sumEnvBytes(dir string) int64 {
	var tot int64
	for _, n := range freezeDryTargets {
		p := filepath.Join(dir, n)
		if st, err := os.Lstat(p); err == nil && st.IsDir() && st.Mode()&os.ModeSymlink == 0 {
			tot += fsutil.MeasureDir(p).PhysicalBytes
		}
	}
	return tot
}
