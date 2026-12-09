package scan

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/wjayesh/spaceguard/internal/config"
	"github.com/wjayesh/spaceguard/internal/fsutil"
)

type Classification struct {
	Path      string    `json:"path"`
	Note      string    `json:"note"`
	UpdatedAt time.Time `json:"updated_at"`
}

func ClassificationsPath() string {
	return filepath.Join(config.StateDir(), "classifications.json")
}

func LoadClassifications() map[string]Classification {
	out := map[string]Classification{}
	b, err := os.ReadFile(ClassificationsPath())
	if err != nil {
		return out
	}
	var list []Classification
	if err := json.Unmarshal(b, &list); err != nil {
		return out
	}
	for _, c := range list {
		out[filepath.Clean(c.Path)] = c
	}
	return out
}

func SaveClassification(path, note string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	m := LoadClassifications()
	m[filepath.Clean(abs)] = Classification{
		Path:      filepath.Clean(abs),
		Note:      strings.TrimSpace(note),
		UpdatedAt: time.Now().UTC(),
	}
	list := make([]Classification, 0, len(m))
	for _, c := range m {
		list = append(list, c)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Path < list[j].Path })

	if err := os.MkdirAll(config.StateDir(), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp := ClassificationsPath() + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, ClassificationsPath())
}

func Run(cfg config.Config, onlyRepo string) (ScanReport, error) {
	start := time.Now()
	disk, err := fsutil.GetDiskStats(config.HomeDir())
	if err != nil {
		disk, _ = fsutil.GetDiskStats("/")
	}

	var repos []string
	if onlyRepo != "" {
		repos = []string{onlyRepo}
	} else {
		repos = DiscoverMainRepos(cfg.ScanRoots)
	}

	gitRepos, worktrees, gitFindings := ScanGitRepos(repos, cfg.FreezeDryDays)
	patternFindings, claimed := ScanBehaviorPatterns(cfg, repos)

	var (
		darkMatter     []DarkMatterItem
		localSnapshots []APFSSnapshotInfo
		snapFindings   []Finding
	)
	if onlyRepo == "" {
		darkMatter = ScanDarkMatter(cfg, claimed, worktrees)
		localSnapshots, snapFindings = ScanAPFSSnapshots(disk.PurgeableBytes)
	}

	// 1. Deduplicate exact-path findings (prefer git-checkpoint-trap over artifact-sprawl).
	checkpointPaths := map[string]bool{}
	for _, f := range gitFindings {
		if f.Detector == "git-checkpoint-trap" {
			checkpointPaths[filepath.Clean(f.Path)] = true
		}
	}
	var findings []Finding
	findings = append(findings, gitFindings...)
	for _, f := range patternFindings {
		if f.Detector == "artifact-sprawl" && checkpointPaths[filepath.Clean(f.Path)] {
			continue
		}
		findings = append(findings, f)
	}
	findings = append(findings, snapFindings...)

	// 2. Assign Kind + user classifications + compute EXCLUSIVE bytes (subtract nested child findings from parent!).
	classes := LoadClassifications()
	for i := range findings {
		findings[i].Path = filepath.Clean(findings[i].Path)
		if findings[i].Kind == "" {
			findings[i].Kind = inferKind(findings[i])
		}
		if c, ok := classes[findings[i].Path]; ok {
			findings[i].Note = c.Note
		}
		findings[i].ExclusiveBytes = findings[i].PhysicalBytes
	}

	// Subtract direct/nested child findings' physical bytes from any parent finding so totals never double-count!
	// Volume-level findings (e.g. apfs-snapshots on / or /System/Volumes/Data) are excluded from path nesting.
	for i := range findings {
		if findings[i].Detector == "apfs-snapshots" || findings[i].Path == "/" {
			continue
		}
		pPrefix := findings[i].Path + string(os.PathSeparator)
		var childSum int64
		for j := range findings {
			if i == j || findings[j].Detector == "apfs-snapshots" {
				continue
			}
			if strings.HasPrefix(findings[j].Path, pPrefix) {
				// Only subtract if findings[j] isn't itself nested inside another child of i
				nestedInOtherChild := false
				for k := range findings {
					if k == i || k == j || findings[k].Detector == "apfs-snapshots" {
						continue
					}
					if strings.HasPrefix(findings[k].Path, pPrefix) &&
						strings.HasPrefix(findings[j].Path, findings[k].Path+string(os.PathSeparator)) {
						nestedInOtherChild = true
						break
					}
				}
				if !nestedInOtherChild {
					childSum += findings[j].PhysicalBytes
				}
			}
		}
		if childSum > 0 {
			excl := findings[i].PhysicalBytes - childSum
			if excl < 0 {
				excl = 0
			}
			findings[i].ExclusiveBytes = excl
			if findings[i].ReclaimableEst > excl {
				findings[i].ReclaimableEst = excl
			}
		}
	}

	for i := range darkMatter {
		darkMatter[i].Path = filepath.Clean(darkMatter[i].Path)
		if c, ok := classes[darkMatter[i].Path]; ok {
			darkMatter[i].Note = c.Note
		}
	}

	sort.Slice(findings, func(i, j int) bool {
		return findings[i].ExclusiveBytes > findings[j].ExclusiveBytes
	})
	sort.Slice(worktrees, func(i, j int) bool {
		return worktrees[i].TotalPhysicalBytes > worktrees[j].TotalPhysicalBytes
	})
	sort.Slice(gitRepos, func(i, j int) bool {
		return gitRepos[i].GitDirPhysicalBytes > gitRepos[j].GitDirPhysicalBytes
	})

	var sum SummaryStats
	sum.TotalFindings = len(findings)
	sum.TotalWorktrees = len(worktrees)
	sum.LocalSnapshotCount = len(localSnapshots)
	for _, wt := range worktrees {
		if wt.Merged {
			sum.MergedWorktreeCount++
		}
		if wt.FreezeDryEligible {
			sum.FreezeDryEligibleCount++
		}
	}
	seenPaths := map[string]bool{}
	for _, f := range findings {
		if seenPaths[f.Path] {
			continue
		}
		seenPaths[f.Path] = true
		sum.TotalLogicalBytes += f.LogicalBytes
		sum.TotalPhysicalBytes += f.ExclusiveBytes

		// Three clean, non-overlapping buckets:
		// 1. SafeFreeableEstBytes: only verified safe lossless/regenerable savings (no fake guesses).
		// 2. ReviewOnDiskBytes: exclusive measured size on disk of review items (not automatic savings).
		// 3. DarkMatterOnDiskBytes: measured size on disk of unclassified folders.
		switch f.Tier {
		case TierLossless:
			sum.SafeFreeableEstBytes += f.ReclaimableEst
		case TierReview:
			sum.ReviewOnDiskBytes += f.ExclusiveBytes
		}
	}
	for _, dm := range darkMatter {
		sum.DarkMatterOnDiskBytes += dm.PhysicalBytes
	}
	sum.LosslessReclaimableEst = sum.SafeFreeableEstBytes
	sum.ReviewReclaimableEst = sum.ReviewOnDiskBytes
	sum.DarkMatterPhysical = sum.DarkMatterOnDiskBytes

	return ScanReport{
		GeneratedAt:    time.Now().UTC(),
		DurationMs:     time.Since(start).Milliseconds(),
		Disk:           disk,
		Summary:        sum,
		LocalSnapshots: localSnapshots,
		DarkMatter:     darkMatter,
		Findings:       findings,
		Worktrees:      worktrees,
		GitRepos:       gitRepos,
	}, nil
}

func inferKind(f Finding) FindingKind {
	switch f.Detector {
	case "git-tmp-garbage", "git-pack-bloat", "heartbeat-loop", "orphaned-transcripts", "apfs-snapshots", "worktree-merged":
		return KindRedundant
	case "dev-env-cache", "contraband-in-output", "shared-store":
		return KindRegenerable
	case "worktree-radar":
		if f.Tier == TierLossless {
			return KindRegenerable
		}
		return KindUserData
	case "agent-state":
		return KindRedundant // compressible text logs/transcripts
	default:
		// git-checkpoint-trap, artifact-sprawl, sqlite-bloat, agent-app-support
		return KindUserData
	}
}
