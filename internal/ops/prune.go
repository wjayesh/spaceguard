package ops

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/wjayesh/spaceguard/internal/config"
	"github.com/wjayesh/spaceguard/internal/fsutil"
	"github.com/wjayesh/spaceguard/internal/scan"
)

type PruneGitResult struct {
	Repo           string                `json:"repo"`
	Apply          bool                  `json:"apply"`
	GarbageFiles   []string              `json:"garbage_files"`
	GarbageBytes   int64                 `json:"garbage_bytes"`
	PackBytes      int64                 `json:"pack_bytes"`
	CodexRefs      int                   `json:"codex_checkpoint_refs"`
	T3Refs         int                   `json:"t3_checkpoint_refs"`
	NextSteps      []string              `json:"next_steps,omitempty"`
	FreeSpaceDelta fsutil.FreeSpaceDelta `json:"free_space_delta"`
}

// PruneGit safely cleans aborted tmp_pack_* / tmp_obj_* git garbage files (never touches active git writes
// or user branches), and reports exact manual steps if large unreachable packs exist.
func PruneGit(repo string, apply bool) (PruneGitResult, error) {
	abs, err := filepath.Abs(repo)
	if err != nil {
		return PruneGitResult{}, err
	}
	gitObj := filepath.Join(abs, ".git", "objects")
	if st, err := os.Stat(gitObj); err != nil || !st.IsDir() {
		return PruneGitResult{}, fmt.Errorf("%s is not a main git repo", abs)
	}
	before, _ := fsutil.GetDiskStats(abs)
	res := PruneGitResult{Repo: abs, Apply: apply}

	// Refuse to touch .git/objects if a git process is actively holding it
	if active, procs := fsutil.HasActiveProcess(gitObj); active && apply {
		return res, fmt.Errorf("active process in %s (%v); refusing to prune", gitObj, procs)
	}

	_ = filepath.WalkDir(gitObj, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		name := d.Name()
		if strings.HasPrefix(name, "tmp_pack_") || strings.HasPrefix(name, "tmp_obj_") {
			fst, fi, err := fsutil.StatFile(p)
			if err != nil {
				return nil
			}
			// Require at least 1 hour idle so an in-flight git fetch/commit is never disturbed.
			if time.Since(fi.ModTime()) < time.Hour {
				return nil
			}
			if apply && (fsutil.HasOpenFile(p) || os.Remove(p) != nil) {
				return nil
			}
			res.GarbageFiles = append(res.GarbageFiles, p)
			res.GarbageBytes += fst.PhysicalBytes
		}
		return nil
	})

	// Report pack size and shadow refs for transparent human review
	gitInfos, _, _ := scan.ScanGitRepos([]string{abs}, 5)
	if len(gitInfos) > 0 {
		gi := gitInfos[0]
		res.PackBytes = gi.PackBytes
		res.CodexRefs = gi.CodexCheckpointRefs
		res.T3Refs = gi.T3CheckpointRefs
		if gi.PackBytes >= 2<<30 {
			res.NextSteps = append(res.NextSteps,
				fmt.Sprintf("Pack store is %s across %d packs. Ensure enough free space (>= pack size) before running: git -C %q gc --prune=now", fsutil.HumanBytes(gi.PackBytes), gi.PackCount, abs),
			)
		}
		if len(gi.UnignoredLargeDirs) > 0 {
			res.NextSteps = append(res.NextSteps,
				fmt.Sprintf("Unignored large dirs (%s) can be re-ingested by agent checkpoints; add them to %s/.git/info/exclude or move them to scratch.", strings.Join(gi.UnignoredLargeDirs, ", "), abs),
			)
		}
	}

	after, _ := fsutil.GetDiskStats(abs)
	res.FreeSpaceDelta = fsutil.MeasureDelta(before, after)
	return res, nil
}

type BallastStatus struct {
	Path          string `json:"path"`
	Exists        bool   `json:"exists"`
	PhysicalBytes int64  `json:"physical_bytes"`
}

func GetBallastStatus(cfg config.Config) BallastStatus {
	fst, _, err := fsutil.StatFile(cfg.BallastPath)
	if err != nil {
		return BallastStatus{Path: cfg.BallastPath, Exists: false}
	}
	return BallastStatus{Path: cfg.BallastPath, Exists: true, PhysicalBytes: fst.PhysicalBytes}
}

func CreateBallast(cfg config.Config, sizeBytes int64) (BallastStatus, error) {
	if sizeBytes <= 0 {
		sizeBytes = 15 << 30
	}
	if err := os.MkdirAll(filepath.Dir(cfg.BallastPath), 0o755); err != nil {
		return BallastStatus{}, err
	}
	disk, err := fsutil.GetDiskStats(filepath.Dir(cfg.BallastPath))
	if err == nil && int64(disk.AvailBytes) < sizeBytes+(10<<30) {
		return BallastStatus{}, fmt.Errorf("not enough free space (%s avail) to reserve %s ballast safely while keeping 10 GiB headroom", fsutil.HumanUintBytes(disk.AvailBytes), fsutil.HumanBytes(sizeBytes))
	}
	// Use macOS mkfile so APFS allocates real physical blocks (not a sparse zero-block file)
	mb := sizeBytes / (1 << 20)
	cmd := exec.Command("mkfile", fmt.Sprintf("%dm", mb), cfg.BallastPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		return BallastStatus{}, fmt.Errorf("mkfile failed: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	return GetBallastStatus(cfg), nil
}

func ReleaseBallast(cfg config.Config) (fsutil.FreeSpaceDelta, error) {
	before, _ := fsutil.GetDiskStats("/")
	if err := os.Remove(cfg.BallastPath); err != nil && !os.IsNotExist(err) {
		return fsutil.FreeSpaceDelta{}, err
	}
	after, _ := fsutil.GetDiskStats("/")
	return fsutil.MeasureDelta(before, after), nil
}

type NightlyReceipt struct {
	PreRunEstimate *int64                `json:"pre_run_estimate_bytes,omitempty"`
	EstimateSource string                `json:"estimate_source,omitempty"`
	FileSavings    *int64                `json:"file_savings_bytes,omitempty"`
	Timestamp      time.Time             `json:"timestamp"`
	Apply          bool                  `json:"apply"`
	Dedupe         DedupeResult          `json:"dedupe"`
	Compress       CompressResult        `json:"compress"`
	FreezeDry      FreezeDryResult       `json:"freeze_dry"`
	Composted      []CompostReceipt      `json:"composted"`
	CompostErrors  []string              `json:"compost_errors,omitempty"`
	GitTmpCleaned  int                   `json:"git_tmp_cleaned,omitempty"`
	GitTmpBytes    int64                 `json:"git_tmp_bytes,omitempty"`
	FreeSpaceDelta fsutil.FreeSpaceDelta `json:"free_space_delta"`
}

// fileSavings measures changes to file allocations, not unique APFS blocks.
// Cloning changes sharing without reducing the individual file sizes.
func (r NightlyReceipt) fileSavings() int64 {
	n := r.Compress.SavedPhysBytes + r.FreezeDry.TotalEstBytes + r.GitTmpBytes
	for _, c := range r.Composted {
		n += c.OriginalPhysical - c.ArchiveBytes
	}
	return n
}

// RunNightly executes ONLY the lossless operations (APFS dedupe, transparent APFS compress,
// idle worktree freeze-dry, cold folder compost, and aborted git tmp_pack/tmp_obj garbage).
// NEVER deletes composted archives or user code.
func RunNightly(cfg config.Config, apply bool, displayed *int64) (NightlyReceipt, error) {
	receipt := NightlyReceipt{
		Timestamp: time.Now().UTC(),
		Apply:     apply,
	}

	if apply {
		if displayed != nil {
			receipt.PreRunEstimate, receipt.EstimateSource = displayed, "menubar"
		} else {
			rep, err := scan.Run(cfg, "")
			if err != nil {
				return receipt, fmt.Errorf("pre-run scan: %w", err)
			}
			estimate := rep.Summary.SafeFreeableEstBytes
			receipt.PreRunEstimate, receipt.EstimateSource = &estimate, "scan"
			fsutil.ClearDirCache()
		}
	}
	before, err := fsutil.GetDiskStats("/")
	if err != nil {
		return receipt, err
	}
	// 1. APFS CoW Dedupe across scan roots
	dedupeRes, _ := Dedupe(DedupeOptions{
		Paths:    cfg.ScanRoots,
		MinBytes: cfg.DedupeMinBytes,
		ColdMins: cfg.DedupeColdMins,
		Apply:    apply,
	})
	receipt.Dedupe = dedupeRes

	// 2. Transparent APFS compression on cold agent transcripts & logs
	home := config.HomeDir()
	compressPaths := []string{
		filepath.Join(home, ".claude", "projects"),
		filepath.Join(home, ".codex", "sessions"),
	}
	compRes, _ := Compress(CompressOptions{
		Paths:    compressPaths,
		ColdDays: cfg.CompressColdDays,
		Apply:    apply,
	})
	receipt.Compress = compRes

	// 3. Worktree freeze-dry on idle secondary worktrees
	fdRes, _ := FreezeDry(cfg, FreezeDryOptions{
		IdleDays: cfg.FreezeDryDays,
		Apply:    apply,
	})
	receipt.FreezeDry = fdRes

	// 4. Cold artifact folder compost (aligned with scan's SuspectOutputDirs)
	repos := scan.DiscoverMainRepos(cfg.ScanRoots)
	for _, repo := range repos {
		for _, sub := range scan.SuspectOutputDirs {
			artDir := filepath.Join(repo, sub)
			st, err := os.Lstat(artDir)
			if err != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
				continue
			}

			// If the entire artifact dir is cold (>= CompostColdDays) and >= 100 MiB,
			// compost it directly (matching scan's TierLossless artifact-sprawl finding),
			// except unignored dirs which are flagged as TierReview git-checkpoint-trap.
			uTop := fsutil.MeasureDir(artDir)
			if uTop.PhysicalBytes >= 100<<20 {
				topAge := int(time.Since(uTop.NewestModTime).Hours() / 24)
				isIgnored := exec.Command("git", "-C", repo, "check-ignore", "-q", sub).Run() == nil
				if topAge >= cfg.CompostColdDays && isIgnored {
					if cr, err := Compost(artDir, apply); err == nil {
						receipt.Composted = append(receipt.Composted, cr.Receipt)
					} else {
						receipt.CompostErrors = append(receipt.CompostErrors, fmt.Sprintf("%s: %v", artDir, err))
					}
					continue
				}
			}

			// Otherwise, check immediate gitignored subdirectories >= 200 MiB that are cold.
			entries, err := os.ReadDir(artDir)
			if err != nil {
				continue
			}
			for _, e := range entries {
				if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
					continue
				}
				cand := filepath.Join(artDir, e.Name())
				relCand := filepath.Join(sub, e.Name())
				if exec.Command("git", "-C", repo, "check-ignore", "-q", relCand).Run() != nil {
					continue // Never compost tracked or unignored repo subdirectories
				}
				u := fsutil.MeasureDir(cand)
				if u.PhysicalBytes < 200<<20 {
					continue
				}
				ageDays := int(time.Since(u.NewestModTime).Hours() / 24)
				if ageDays >= cfg.CompostColdDays {
					if cr, err := Compost(cand, apply); err == nil {
						receipt.Composted = append(receipt.Composted, cr.Receipt)
					} else {
						receipt.CompostErrors = append(receipt.CompostErrors, fmt.Sprintf("%s: %v", cand, err))
					}
				}
			}
		}

		// 5. Clean aborted git tmp_pack_*/tmp_obj_* garbage if present (100% lossless).
		if hasGitTmpGarbage(repo) {
			if pr, err := PruneGit(repo, apply); err == nil && len(pr.GarbageFiles) > 0 {
				receipt.GitTmpCleaned += len(pr.GarbageFiles)
				receipt.GitTmpBytes += pr.GarbageBytes
			}
		}
	}

	after, err := fsutil.GetDiskStats("/")
	if err != nil {
		return receipt, fmt.Errorf("post-run disk stats: %w", err)
	}
	receipt.FreeSpaceDelta = fsutil.MeasureDelta(before, after)
	if apply {
		savings := receipt.fileSavings()
		receipt.FileSavings = &savings
		if err := appendReceipt(receipt); err != nil {
			return receipt, fmt.Errorf("pass completed but saving receipt failed: %w", err)
		}
		fsutil.ClearDirCache()
		if rep, err := scan.Run(cfg, ""); err == nil {
			_ = scan.SaveReport(rep)
		}
	}
	return receipt, nil
}

func appendReceipt(r NightlyReceipt) error {
	if err := os.MkdirAll(config.ConfigDir(), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(config.ConfigDir(), "runs.jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	err = json.NewEncoder(f).Encode(r)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	return closeErr
}

func hasGitTmpGarbage(repo string) bool {
	for _, dir := range []string{
		filepath.Join(repo, ".git", "objects"),
		filepath.Join(repo, ".git", "objects", "pack"),
	} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			n := e.Name()
			if strings.HasPrefix(n, "tmp_pack_") || strings.HasPrefix(n, "tmp_obj_") {
				return true
			}
		}
	}
	return false
}
