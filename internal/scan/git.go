package scan

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/wjayesh/spaceguard/internal/fsutil"
)

var envDirNames = []string{
	"node_modules", ".venv", "venv", ".tox", ".nox", ".mypy_cache", ".next", ".pytest_cache", ".ruff_cache",
}

var SuspectOutputDirs = []string{
	"output", "outputs", ".artifacts", ".artifact-work", "run-artifacts",
	"final-reports", "final-reports-v2", "reports", "tmp", "export", ".ao",
}

// DiscoverMainRepos finds git repositories (where .git is a directory, not a worktree file) directly under roots.
func DiscoverMainRepos(roots []string) []string {
	var repos []string
	seen := map[string]bool{}
	for _, root := range roots {
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			p := filepath.Join(root, e.Name())
			st, err := os.Stat(filepath.Join(p, ".git"))
			if err == nil && st.IsDir() && !seen[p] {
				seen[p] = true
				repos = append(repos, p)
			}
		}
	}
	return repos
}

func ScanGitRepos(repos []string, freezeDryDays int) ([]GitBloatInfo, []WorktreeInfo, []Finding) {
	var (
		mu       sync.Mutex
		gitInfos []GitBloatInfo
		allWts   []WorktreeInfo
		findings []Finding
		wg       sync.WaitGroup
	)

	sem := make(chan struct{}, 6)
	for _, repo := range repos {
		wg.Add(1)
		go func(r string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			gi, wts, fds := inspectSingleRepo(r, freezeDryDays)
			mu.Lock()
			if gi.GitDirPhysicalBytes > 256<<20 || gi.GarbageBytes > 0 || gi.CodexCheckpointRefs > 0 || gi.T3CheckpointRefs > 0 || len(gi.UnignoredLargeDirs) > 0 || gi.ExtraWorktrees > 0 {
				gitInfos = append(gitInfos, gi)
			}
			allWts = append(allWts, wts...)
			findings = append(findings, fds...)
			mu.Unlock()
		}(repo)
	}
	wg.Wait()
	return gitInfos, allWts, findings
}

func inspectSingleRepo(repo string, freezeDryDays int) (GitBloatInfo, []WorktreeInfo, []Finding) {
	var (
		gi       = GitBloatInfo{RepoPath: repo}
		wts      []WorktreeInfo
		findings []Finding
	)

	// 1. git count-objects -v (fast, no walking whole worktree)
	if out, err := exec.Command("git", "-C", repo, "count-objects", "-v").Output(); err == nil {
		for _, line := range strings.Split(string(out), "\n") {
			parts := strings.SplitN(line, ":", 2)
			if len(parts) != 2 {
				continue
			}
			k := strings.TrimSpace(parts[0])
			v, _ := strconv.ParseInt(strings.TrimSpace(parts[1]), 10, 64)
			switch k {
			case "packs":
				gi.PackCount = int(v)
			case "size-pack":
				gi.PackBytes = v * 1024
			case "garbage":
				gi.GarbageCount = int(v)
			case "size-garbage":
				gi.GarbageBytes = v * 1024
			}
		}
	}

	gitDir := filepath.Join(repo, ".git")
	if gi.PackBytes > 50<<20 || gi.GarbageBytes > 0 {
		u := fsutil.MeasureDir(gitDir)
		gi.GitDirPhysicalBytes = u.PhysicalBytes
	} else {
		gi.GitDirPhysicalBytes = gi.PackBytes + gi.GarbageBytes
	}

	// 2. Shadow checkpoint refs (refs/codex/*, refs/t3/*)
	if out, err := exec.Command("git", "-C", repo, "for-each-ref", "--format=%(refname)", "refs/codex/", "refs/t3/").Output(); err == nil {
		for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			if strings.HasPrefix(line, "refs/codex/") {
				gi.CodexCheckpointRefs++
			} else if strings.HasPrefix(line, "refs/t3/") {
				gi.T3CheckpointRefs++
			}
		}
	}

	// 3. Check unignored large artifact dirs inside repo (2x .git pack amplification risk)
	for _, sub := range SuspectOutputDirs {
		p := filepath.Join(repo, sub)
		st, err := os.Stat(p)
		if err != nil || !st.IsDir() {
			continue
		}
		// Is it gitignored? exit 0 = ignored, exit 1 = NOT ignored
		if err := exec.Command("git", "-C", repo, "check-ignore", "-q", sub).Run(); err != nil {
			u := fsutil.MeasureDir(p)
			if u.PhysicalBytes >= 100<<20 { // >= 100 MiB unignored!
				gi.UnignoredLargeDirs = append(gi.UnignoredLargeDirs, fmt.Sprintf("%s (%s)", sub, fsutil.HumanBytes(u.PhysicalBytes)))
				findings = append(findings, Finding{
					ID:             "unignored-artifact:" + p,
					Detector:       "git-checkpoint-trap",
					Category:       "git_bloat",
					Tier:           TierReview,
					Path:           p,
					Repo:           filepath.Base(repo),
					Summary:        fmt.Sprintf("Unignored %s/ (%s, %d files, %dd old) with %d agent checkpoint refs — 2x .git pack risk", sub, fsutil.HumanBytes(u.PhysicalBytes), u.FileCount, daysSince(u.NewestModTime), gi.CodexCheckpointRefs+gi.T3CheckpointRefs),
					RecommendedCmd: fmt.Sprintf("Add %s/ to %s/.git/info/exclude (confirm first) or compost/move to scratch", sub, repo),
					LogicalBytes:   u.LogicalBytes,
					PhysicalBytes:  u.PhysicalBytes,
					ReclaimableEst: 0,
					AgeDays:        daysSince(u.NewestModTime),
					BirthCert:      fsutil.ReadBirthCert(p),
				})
			}
		}
	}

	// Emit git garbage finding (100% safe to remove!)
	if gi.GarbageBytes > 0 {
		findings = append(findings, Finding{
			ID:             "git-garbage:" + repo,
			Detector:       "git-tmp-garbage",
			Category:       "git_bloat",
			Tier:           TierLossless,
			Path:           filepath.Join(repo, ".git", "objects"),
			Repo:           filepath.Base(repo),
			Summary:        fmt.Sprintf("%d aborted git tmp_pack/tmp_obj garbage files (%s)", gi.GarbageCount, fsutil.HumanBytes(gi.GarbageBytes)),
			RecommendedCmd: fmt.Sprintf("spaceguard prune-git %q --apply", repo),
			LogicalBytes:   gi.GarbageBytes,
			PhysicalBytes:  gi.GarbageBytes,
			ReclaimableEst: gi.GarbageBytes,
		})
	}

	// Emit oversized .git pack bloat finding (> 2 GiB) — report measured size, leave savings to dry-run/gc
	if gi.PackBytes >= 2<<30 {
		findings = append(findings, Finding{
			ID:             "git-pack-bloat:" + repo,
			Detector:       "git-pack-bloat",
			Category:       "git_bloat",
			Tier:           TierReview,
			Path:           filepath.Join(repo, ".git", "objects", "pack"),
			Repo:           filepath.Base(repo),
			Summary:        fmt.Sprintf("Oversized .git pack store: %s across %d packs (%d codex refs, %d t3 refs)", fsutil.HumanBytes(gi.PackBytes), gi.PackCount, gi.CodexCheckpointRefs, gi.T3CheckpointRefs),
			RecommendedCmd: fmt.Sprintf("spaceguard prune-git %q", repo),
			LogicalBytes:   gi.PackBytes,
			PhysicalBytes:  gi.GitDirPhysicalBytes,
			ReclaimableEst: 0,
			Meta: map[string]any{
				"pack_count":     gi.PackCount,
				"codex_refs":     gi.CodexCheckpointRefs,
				"t3_refs":        gi.T3CheckpointRefs,
				"unignored_dirs": gi.UnignoredLargeDirs,
			},
		})
	}

	// 4. Worktree Radar across all 4 locations
	if out, err := exec.Command("git", "-C", repo, "worktree", "list", "--porcelain").Output(); err == nil {
		blocks := strings.Split(strings.TrimSpace(string(out)), "\n\n")
		if len(blocks) > 1 {
			gi.ExtraWorktrees = len(blocks) - 1
			bases := resolveBaseRefs(repo)
			for _, b := range blocks[1:] {
				wt := parseWorktreeBlock(repo, b, freezeDryDays, bases)
				if wt.Path == "" {
					continue
				}
				wts = append(wts, wt)
				if wt.Merged && wt.DirtyFiles == 0 {
					summary := fmt.Sprintf("Merged worktree (%s, %s, branch=%s merged into %s, clean, %dd idle)", fsutil.HumanBytes(wt.TotalPhysicalBytes), wt.LocationKind, wt.Branch, wt.MergedInto, wt.IdleDays)
					if wt.EnvBytes >= 50<<20 {
						summary += fmt.Sprintf("; includes %s regenerable envs", fsutil.HumanBytes(wt.EnvBytes))
					}
					findings = append(findings, Finding{
						ID:             "worktree-merged:" + wt.Path,
						Detector:       "worktree-merged",
						Category:       "worktrees",
						Tier:           TierReview,
						Kind:           KindRedundant,
						Path:           wt.Path,
						Repo:           filepath.Base(repo),
						Summary:        summary,
						RecommendedCmd: fmt.Sprintf("git -C %q worktree remove %q", repo, wt.Path),
						LogicalBytes:   wt.TotalLogicalBytes,
						PhysicalBytes:  wt.TotalPhysicalBytes,
						ReclaimableEst: 0,
						AgeDays:        wt.IdleDays,
						Meta: map[string]any{
							"branch":        wt.Branch,
							"merged_into":   wt.MergedInto,
							"dirty_files":   0,
							"location_kind": wt.LocationKind,
							"env_bytes":     wt.EnvBytes,
						},
					})
				} else if wt.Merged && wt.DirtyFiles > 0 {
					findings = append(findings, Finding{
						ID:             "worktree-merged:" + wt.Path,
						Detector:       "worktree-merged",
						Category:       "worktrees",
						Tier:           TierReview,
						Kind:           KindUserData,
						Path:           wt.Path,
						Repo:           filepath.Base(repo),
						Summary:        fmt.Sprintf("Merged worktree with %d uncommitted file(s) (%s, %s, branch=%s merged into %s, %dd idle)", wt.DirtyFiles, fsutil.HumanBytes(wt.TotalPhysicalBytes), wt.LocationKind, wt.Branch, wt.MergedInto, wt.IdleDays),
						RecommendedCmd: fmt.Sprintf("Review dirty files in %q, then git -C %q worktree remove %q", wt.Path, repo, wt.Path),
						LogicalBytes:   wt.TotalLogicalBytes,
						PhysicalBytes:  wt.TotalPhysicalBytes,
						ReclaimableEst: 0,
						AgeDays:        wt.IdleDays,
						Meta: map[string]any{
							"branch":        wt.Branch,
							"merged_into":   wt.MergedInto,
							"dirty_files":   wt.DirtyFiles,
							"location_kind": wt.LocationKind,
						},
					})
				} else if wt.FreezeDryEligible && wt.EnvBytes >= 50<<20 {
					findings = append(findings, Finding{
						ID:             "worktree-freezedry:" + wt.Path,
						Detector:       "worktree-radar",
						Category:       "worktrees",
						Tier:           TierLossless,
						Path:           wt.Path,
						Repo:           filepath.Base(repo),
						Summary:        fmt.Sprintf("Idle worktree (%dd untouched, %s) has %s of regenerable envs (%s); code/git stay 100%% intact", wt.IdleDays, wt.LocationKind, fsutil.HumanBytes(wt.EnvBytes), strings.Join(wt.EnvDirs, ", ")),
						RecommendedCmd: fmt.Sprintf("spaceguard freeze-dry --worktree %q --apply", wt.Path),
						LogicalBytes:   wt.EnvBytes,
						PhysicalBytes:  wt.EnvBytes,
						ReclaimableEst: wt.EnvBytes,
						AgeDays:        wt.IdleDays,
					})
				} else if wt.TotalPhysicalBytes >= 300<<20 {
					findings = append(findings, Finding{
						ID:             "worktree-heavy:" + wt.Path,
						Detector:       "worktree-radar",
						Category:       "worktrees",
						Tier:           TierReview,
						Path:           wt.Path,
						Repo:           filepath.Base(repo),
						Summary:        fmt.Sprintf("Heavy extra worktree (%s, %s, branch=%s, dirty=%d, idle=%dd)", fsutil.HumanBytes(wt.TotalPhysicalBytes), wt.LocationKind, wt.Branch, wt.DirtyFiles, wt.IdleDays),
						RecommendedCmd: fmt.Sprintf("Inspect or compost artifacts inside %q", wt.Path),
						LogicalBytes:   wt.TotalLogicalBytes,
						PhysicalBytes:  wt.TotalPhysicalBytes,
						ReclaimableEst: 0,
						AgeDays:        wt.IdleDays,
					})
				}
			}
		}
	}

	return gi, wts, findings
}

type baseRefCandidate struct {
	ref       string
	shortName string
	sha       string
}

func resolveBaseRefs(repo string) []baseRefCandidate {
	var (
		out      []baseRefCandidate
		seenRefs = map[string]bool{}
		seenSHAs = map[string]bool{}
	)
	add := func(ref, shortName string) {
		if ref == "" || seenRefs[ref] {
			return
		}
		b, err := exec.Command("git", "-C", repo, "rev-parse", "--verify", "--quiet", ref+"^{commit}").Output()
		if err != nil {
			return
		}
		sha := strings.TrimSpace(string(b))
		if sha == "" || seenSHAs[sha] {
			return
		}
		seenRefs[ref] = true
		seenSHAs[sha] = true
		out = append(out, baseRefCandidate{ref: ref, shortName: shortName, sha: sha})
	}

	if b, err := exec.Command("git", "-C", repo, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD").Output(); err == nil {
		ref := strings.TrimSpace(string(b))
		if ref != "" {
			short := strings.TrimPrefix(ref, "origin/")
			add(ref, short)
			add(short, short)
		}
	}
	add("origin/main", "main")
	add("main", "main")
	add("origin/master", "master")
	add("master", "master")

	if len(out) == 0 {
		if b, err := exec.Command("git", "-C", repo, "symbolic-ref", "--quiet", "--short", "HEAD").Output(); err == nil {
			head := strings.TrimSpace(string(b))
			add(head, head)
		}
	}
	return out
}

func detectMergedInto(mainRepo, branch string, bases []baseRefCandidate, idleDays int) string {
	if branch == "" || branch == "(detached)" || len(bases) == 0 {
		return ""
	}
	branchRef := "refs/heads/" + branch
	bOut, err := exec.Command("git", "-C", mainRepo, "rev-parse", "--verify", "--quiet", branchRef+"^{commit}").Output()
	if err != nil {
		return ""
	}
	branchSHA := strings.TrimSpace(string(bOut))
	if branchSHA == "" {
		return ""
	}

	for _, base := range bases {
		if branch == base.shortName {
			continue
		}
		// 1. Regular merge or fast-forward merge: every commit on branch is an ancestor of base.
		if err := exec.Command("git", "-C", mainRepo, "merge-base", "--is-ancestor", branchRef, base.ref).Run(); err == nil {
			// Avoid false positives on a freshly created branch off base with 0 commits yet.
			if branchSHA != base.sha || idleDays >= 1 {
				return base.ref
			}
			continue
		}
		// 2. Rebased or single-commit squash-merged branch: all commits have patch-equivalent commits in base.
		if cherryOut, err := exec.Command("git", "-C", mainRepo, "cherry", base.ref, branchRef).Output(); err == nil {
			lines := strings.Split(strings.TrimSpace(string(cherryOut)), "\n")
			if len(lines) > 0 && lines[0] != "" {
				allMerged := true
				for _, l := range lines {
					if !strings.HasPrefix(l, "- ") {
						allMerged = false
						break
					}
				}
				if allMerged {
					return base.ref
				}
			}
		}
	}
	return ""
}

func parseWorktreeBlock(mainRepo, block string, freezeDryDays int, bases []baseRefCandidate) WorktreeInfo {
	wt := WorktreeInfo{MainRepo: mainRepo}
	for _, line := range strings.Split(block, "\n") {
		switch {
		case strings.HasPrefix(line, "worktree "):
			wt.Path = strings.TrimPrefix(line, "worktree ")
		case strings.HasPrefix(line, "branch "):
			wt.Branch = strings.TrimPrefix(strings.TrimPrefix(line, "branch "), "refs/heads/")
		case line == "detached":
			wt.Detached = true
			if wt.Branch == "" {
				wt.Branch = "(detached)"
			}
		}
	}
	if wt.Path == "" {
		return wt
	}
	if _, err := os.Stat(wt.Path); err != nil {
		wt.LocationKind = "missing"
		return wt
	}

	switch {
	case strings.Contains(wt.Path, "/.codex/worktrees/"):
		wt.LocationKind = "codex"
	case strings.Contains(wt.Path, "/.claude/worktrees/"):
		wt.LocationKind = "claude_nested"
	case strings.Contains(wt.Path, "/.worktrees/"):
		wt.LocationKind = "worktrees_home"
	case strings.Contains(wt.Path, "/.t3/worktrees/"):
		wt.LocationKind = "t3"
	default:
		wt.LocationKind = "sibling"
	}

	if out, err := exec.Command("git", "-C", wt.Path, "status", "--porcelain").Output(); err == nil {
		s := strings.TrimSpace(string(out))
		if s != "" {
			wt.DirtyFiles = len(strings.Split(s, "\n"))
		}
	}

	u := fsutil.MeasureDir(wt.Path)
	wt.TotalLogicalBytes = u.LogicalBytes
	wt.TotalPhysicalBytes = u.PhysicalBytes
	wt.IdleDays = daysSince(u.NewestModTime)

	for _, envName := range envDirNames {
		ep := filepath.Join(wt.Path, envName)
		if st, err := os.Lstat(ep); err == nil && st.IsDir() && st.Mode()&os.ModeSymlink == 0 {
			eu := fsutil.MeasureDir(ep)
			if eu.PhysicalBytes > 0 {
				wt.EnvBytes += eu.PhysicalBytes
				wt.EnvDirs = append(wt.EnvDirs, envName)
			}
		}
	}
	wt.FreezeDryEligible = wt.IdleDays >= freezeDryDays && wt.EnvBytes > 0
	if !wt.Detached && wt.Branch != "" {
		if target := detectMergedInto(mainRepo, wt.Branch, bases, wt.IdleDays); target != "" {
			wt.Merged = true
			wt.MergedInto = target
		}
	}
	return wt
}

func daysSince(t time.Time) int {
	if t.IsZero() {
		return 0
	}
	d := int(time.Since(t).Hours() / 24)
	if d < 0 {
		return 0
	}
	return d
}
