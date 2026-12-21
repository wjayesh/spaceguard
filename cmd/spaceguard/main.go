package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/wjayesh/spaceguard/internal/config"
	"github.com/wjayesh/spaceguard/internal/daemon"
	"github.com/wjayesh/spaceguard/internal/fsutil"
	"github.com/wjayesh/spaceguard/internal/initcmd"
	"github.com/wjayesh/spaceguard/internal/menubar"
	"github.com/wjayesh/spaceguard/internal/ops"
	"github.com/wjayesh/spaceguard/internal/scan"
	"github.com/wjayesh/spaceguard/internal/update"
)

var version = "0.2.1"

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(0)
	}

	sub := os.Args[1]
	args := os.Args[2:]

	var err error
	switch sub {
	case "scan":
		err = cmdScan(args)
	case "status":
		err = cmdStatus(args)
	case "statusline":
		err = cmdStatusline()
	case "init":
		err = cmdInit(args)
	case "dedupe":
		err = cmdDedupe(args)
	case "compress":
		err = cmdCompress(args)
	case "freeze-dry":
		err = cmdFreezeDry(args)
	case "compost":
		err = cmdCompost(args)
	case "uncompost":
		err = cmdUncompost(args)
	case "prune-git":
		err = cmdPruneGit(args)
	case "nightly":
		err = cmdNightly(args)
	case "ballast":
		err = cmdBallast(args)
	case "daemon":
		err = cmdDaemon(args)
	case "menubar":
		err = cmdMenubar(args)
	case "ignore":
		err = cmdIgnore(args)
	case "classify":
		err = cmdClassify(args)
	case "update":
		err = cmdUpdate(args)
	case "watch-tick":
		err = cmdWatchTick()
	case "version", "--version", "-v":
		fmt.Printf("spaceguard %s\n", version)
	case "help", "--help", "-h":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n\n", sub)
		printUsage()
		os.Exit(1)
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Print(`spaceguard — agent-aware macOS disk hygiene & lossless space recovery

Phase 1 (Inspect & Prevent):
  scan [--json] [--summary] [--save]    Run all bloat detectors + Dark Matter (exclusive bytes)
  status                                Run scan and print 1-screen disk & reclaimable summary
  init [--apply]                        Preview/install SKILL.md + compact CLAUDE.md/AGENTS.md rules
  classify <path> "<note>"              Record a persistent note for a Dark Matter / custom folder
  ignore <path>                         Permanently exclude a folder from Dark Matter alerts
  update [--check] [--json]             Check GitHub Releases for a newer SpaceGuard version

Phase 2 (Lossless Shrinking & Safe Actions — dry-run by default; pass --apply to execute):
  dedupe <path...> [--apply]            APFS Copy-on-Write clonefile deduplication (0 files deleted)
  compress <path...> [--apply]          Transparent APFS compression on cold logs/JSONL (~10x smaller)
  freeze-dry [--worktree <p>] [--apply] Strip regenerable envs from idle worktrees (keeps all code/git)
  compost <dir> [--apply]               Archive cold folder to .tar.zst (never auto-deletes)
  uncompost <file.tar.zst>              Restore a composted archive
  prune-git <repo> [--apply]            Remove aborted tmp_pack_*/tmp_obj_* garbage & inspect packs
  nightly [--apply]                     Run all 4 lossless ops (used by launchd overnight schedule)
  ballast [status|create|release]       Manage optional 15 GiB emergency ballast airbag

Phase 3 (Ambient / Menu Bar / Setup):
  menubar [snapshot|status|install|uninstall] Native macOS menu bar app (pass --apply to install)
  daemon [status|install|uninstall]     Manage macOS launchd background plists (--nightly-only|--watch-only)
  statusline                            Ultra-fast (<10ms) segment for Claude Code statusline
  watch-tick                            Single lightweight spike-check & xattr birth-certificate pass
`)
}

func emitJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func isTTY(f *os.File) bool {
	st, err := f.Stat()
	if err != nil {
		return false
	}
	return (st.Mode() & os.ModeCharDevice) != 0
}

func maybeNotifyUpdateStderr() {
	// Never pollute non-TTY / piped / scheduled / --json runs!
	if !isTTY(os.Stderr) || !isTTY(os.Stdout) {
		return
	}
	res := update.CheckIfDue(version, false)
	if res.UpdateAvailable {
		fmt.Fprintf(os.Stderr, "\n[spaceguard] Update available: v%s -> v%s (%s)\n", res.CurrentVersion, res.LatestVersion, res.ReleaseURL)
	}
}

func cmdScan(args []string) error {
	fs := flag.NewFlagSet("scan", flag.ExitOnError)
	asJSON := fs.Bool("json", false, "output full structured JSON")
	summary := fs.Bool("summary", false, "output compact JSON summary (disk, summary, dark_matter, top 10 findings)")
	save := fs.Bool("save", false, "save scan report to ~/.local/share/spaceguard/last_scan.json")
	repo := fs.String("repo", "", "scan only a single repository path")
	_ = fs.Parse(args)

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	report, err := scan.Run(cfg, *repo)
	if err != nil {
		return err
	}
	if *save && *repo == "" {
		if err := scan.SaveReport(report); err != nil {
			return err
		}
	}
	if *summary {
		top := report.Findings
		if len(top) > 10 {
			top = top[:10]
		}
		out := map[string]any{
			"generated_at": report.GeneratedAt,
			"duration_ms":  report.DurationMs,
			"disk":         report.Disk,
			"summary":      report.Summary,
			"dark_matter":  report.DarkMatter,
			"top_findings": top,
		}
		if len(report.LocalSnapshots) > 0 {
			out["local_snapshots"] = report.LocalSnapshots
		}
		return emitJSON(out)
	}
	if *asJSON {
		return emitJSON(report)
	}

	fmt.Printf("SpaceGuard Scan (%d ms)\n", report.DurationMs)
	purgeNote := ""
	if report.Disk.PurgeableBytes >= 100<<20 {
		purgeNote = fmt.Sprintf(", %s purgeable", fsutil.HumanUintBytes(report.Disk.PurgeableBytes))
	}
	fmt.Printf("Disk: %s free of %s (%.1f%% used%s)\n",
		fsutil.HumanUintBytes(report.Disk.AvailBytes),
		fsutil.HumanUintBytes(report.Disk.TotalBytes),
		report.Disk.UsedPct,
		purgeNote,
	)
	snapNote := ""
	if len(report.LocalSnapshots) > 0 {
		snapNote = fmt.Sprintf(" | Local snapshots: %d", len(report.LocalSnapshots))
	}
	wtDetail := fmt.Sprintf("%d freeze-dry eligible", report.Summary.FreezeDryEligibleCount)
	if report.Summary.MergedWorktreeCount > 0 {
		wtDetail = fmt.Sprintf("%d merged, %s", report.Summary.MergedWorktreeCount, wtDetail)
	}
	fmt.Printf("Findings: %d | Extra worktrees: %d (%s) | Dark Matter: %d (%s)%s\n",
		report.Summary.TotalFindings,
		report.Summary.TotalWorktrees,
		wtDetail,
		len(report.DarkMatter),
		fsutil.HumanBytes(report.Summary.DarkMatterPhysical),
		snapNote,
	)
	fmt.Printf("Safe to free now (no data lost): ~%s\n", fsutil.HumanBytes(report.Summary.SafeFreeableEstBytes))
	fmt.Printf("Needs your call (size on disk, run dry-run to measure savings): %s\n", fsutil.HumanBytes(report.Summary.ReviewOnDiskBytes))
	fmt.Printf("Dark Matter (unclassified folders on disk): %s (%d folders)\n\n", fsutil.HumanBytes(report.Summary.DarkMatterOnDiskBytes), len(report.DarkMatter))

	fmt.Println("Top Findings:")
	limit := 18
	if len(report.Findings) < limit {
		limit = len(report.Findings)
	}
	for _, f := range report.Findings[:limit] {
		tag := "review"
		if f.Tier == scan.TierLossless {
			tag = "safe"
		} else if f.Tier == scan.TierInfo {
			tag = "info"
		}
		fmt.Printf("  [%-6s] %9s  %-20s  %s\n", tag, fsutil.HumanBytes(f.ExclusiveBytes), f.Detector, f.Summary)
		if f.Note != "" {
			fmt.Printf("           note: %s\n", f.Note)
		}
		if f.RecommendedCmd != "" {
			fmt.Printf("           -> %s\n", f.RecommendedCmd)
		}
	}

	if report.Summary.MergedWorktreeCount > 0 {
		fmt.Println("\nMerged Worktrees (branch already merged — review before removing):")
		shown := 0
		for _, wt := range report.Worktrees {
			if !wt.Merged {
				continue
			}
			if shown < 8 {
				state := "clean"
				if wt.DirtyFiles > 0 {
					state = fmt.Sprintf("%d dirty", wt.DirtyFiles)
				}
				fmt.Printf("  %9s  %s (branch=%s -> %s, %s, %dd idle)\n",
					fsutil.HumanBytes(wt.TotalPhysicalBytes), wt.Path, wt.Branch, wt.MergedInto, state, wt.IdleDays)
			}
			shown++
		}
		if shown > 8 {
			fmt.Printf("  ... and %d more (run `spaceguard scan --json` for full list)\n", shown-8)
		}
	}

	if len(report.LocalSnapshots) > 0 {
		fmt.Println("\nLocal APFS Snapshots (can keep deleted worktrees/files pinned until thinned):")
		maxShow := len(report.LocalSnapshots)
		if maxShow > 8 {
			maxShow = 8
		}
		for _, s := range report.LocalSnapshots[:maxShow] {
			ageStr := ""
			if s.CreatedAt != "" {
				ageStr = fmt.Sprintf(", %dh old", s.AgeHours)
			}
			purgeStr := "non-purgeable"
			if s.Purgeable {
				purgeStr = "purgeable"
			}
			fmt.Printf("  %-12s  %s (%s%s)\n", s.Source, s.Name, purgeStr, ageStr)
		}
		if len(report.LocalSnapshots) > maxShow {
			fmt.Printf("  ... and %d more\n", len(report.LocalSnapshots)-maxShow)
		}
	}

	if len(report.DarkMatter) > 0 {
		fmt.Println("\nDark Matter (unclassified large directories — ask your agent to inspect):")
		for _, dm := range report.DarkMatter {
			extra := ""
			if dm.Note != "" {
				extra = fmt.Sprintf(" [note: %s]", dm.Note)
			} else if dm.BirthCert != nil && dm.BirthCert.Repo != "" {
				extra = fmt.Sprintf(" [birth: %s/%s %s]", dm.BirthCert.Repo, dm.BirthCert.Branch, dm.BirthCert.Created)
			}
			fmt.Printf("  %9s  %s (%d files, %dd old)%s\n", fsutil.HumanBytes(dm.PhysicalBytes), dm.Path, dm.FileCount, dm.AgeDays, extra)
		}
	}
	maybeNotifyUpdateStderr()
	return nil
}

func cmdStatus(args []string) error {
	return cmdScan(args)
}

func cmdStatusline() error {
	disk, err := fsutil.GetDiskStats(config.HomeDir())
	if err != nil {
		return err
	}
	icon := "OK"
	availGB := float64(disk.AvailBytes) / float64(1<<30)
	if availGB < 10 {
		icon = "LOW"
	} else if availGB < 25 {
		icon = "WARN"
	}
	cwd, _ := os.Getwd()
	repoNote := ""
	if cwd != "" {
		repoNote = " · " + filepath.Base(cwd)
	}
	fmt.Printf("SSD %s %s free (%.0f%%)%s\n", icon, fsutil.HumanUintBytes(disk.AvailBytes), disk.UsedPct, repoNote)
	return nil
}

func cmdInit(args []string) error {
	fs := flag.NewFlagSet("init", flag.ExitOnError)
	apply := fs.Bool("apply", false, "write config, install skill, and sync global rules")
	asJSON := fs.Bool("json", false, "output JSON")
	_ = fs.Parse(args)

	res, err := initcmd.Run(*apply)
	if err != nil {
		return err
	}
	if *asJSON {
		return emitJSON(res)
	}
	mode := "DRY-RUN (pass --apply to write)"
	if res.Apply {
		mode = "APPLIED"
	}
	fmt.Printf("SpaceGuard Init [%s]\n", mode)
	for _, a := range res.Actions {
		fmt.Printf("  %-14s %s (%s)\n", a.Status, a.Target, a.Details)
	}
	if !res.Apply {
		fmt.Println("\nExact lines that will be added to CLAUDE.md / AGENTS.md:")
		fmt.Println(res.RulesPreview)
	}
	return nil
}

func cmdDedupe(args []string) error {
	fs := flag.NewFlagSet("dedupe", flag.ExitOnError)
	apply := fs.Bool("apply", false, "apply APFS clonefile deduplication")
	minSize := fs.String("min-size", "1MB", "minimum file size to consider")
	coldMins := fs.Int("cold-mins", 10, "minimum minutes since last modification")
	asJSON := fs.Bool("json", false, "output JSON")
	_ = fs.Parse(args)

	paths := fs.Args()
	if len(paths) == 0 {
		cfg, _ := config.Load()
		paths = cfg.ScanRoots
	}
	mb, err := fsutil.ParseSize(*minSize)
	if err != nil {
		return err
	}
	res, err := ops.Dedupe(ops.DedupeOptions{
		Paths:    paths,
		MinBytes: mb,
		ColdMins: *coldMins,
		Apply:    *apply,
	})
	if err != nil {
		return err
	}
	if *asJSON {
		return emitJSON(res)
	}
	mode := "DRY-RUN"
	if res.Apply {
		mode = "APPLIED"
	}
	fmt.Printf("APFS CoW Dedupe [%s]\n", mode)
	fmt.Printf("Scanned: %d files | Duplicate groups: %d | Deduped: %d | Already cloned: %d | Skipped active: %d\n",
		res.ScannedFiles, res.DuplicateGroups, res.FilesDeduped, res.AlreadyCloned, res.SkippedActive)
	if res.SkippedUnknown > 0 {
		fmt.Printf("Skipped (unknown APFS storage): %d\n", res.SkippedUnknown)
	}
	fmt.Printf("Estimated savings: %s | Disk-wide free-space change: %s\n",
		fsutil.HumanBytes(res.EstimatedSave), fsutil.HumanBytes(res.FreeSpaceDelta.DeltaBytes))
	for _, s := range res.SampleDuplicates {
		fmt.Printf("  dup: %s\n", s)
	}
	return nil
}

func cmdCompress(args []string) error {
	fs := flag.NewFlagSet("compress", flag.ExitOnError)
	apply := fs.Bool("apply", false, "apply transparent APFS compression")
	coldDays := fs.Int("cold-days", 7, "minimum days since last modification")
	asJSON := fs.Bool("json", false, "output JSON")
	_ = fs.Parse(args)

	paths := fs.Args()
	if len(paths) == 0 {
		home := config.HomeDir()
		paths = []string{
			filepath.Join(home, ".claude", "projects"),
			filepath.Join(home, ".codex", "sessions"),
		}
	}
	res, err := ops.Compress(ops.CompressOptions{
		Paths:    paths,
		ColdDays: *coldDays,
		Apply:    *apply,
	})
	if err != nil {
		return err
	}
	if *asJSON {
		return emitJSON(res)
	}
	mode := "DRY-RUN"
	if res.Apply {
		mode = "APPLIED"
	}
	fmt.Printf("Transparent APFS Compression [%s]\n", mode)
	fmt.Printf("Candidates: %d | Compressed: %d | Already compressed: %d | Skipped active: %d\n",
		res.CandidateFiles, res.CompressedFiles, res.AlreadyCompressed, res.SkippedActive)
	fmt.Printf("Before: %s -> After: %s (saved ~%s) | Disk-wide free-space change: %s\n",
		fsutil.HumanBytes(res.BeforePhysBytes), fsutil.HumanBytes(res.AfterPhysBytes),
		fsutil.HumanBytes(res.SavedPhysBytes), fsutil.HumanBytes(res.FreeSpaceDelta.DeltaBytes))
	return nil
}

func cmdFreezeDry(args []string) error {
	fs := flag.NewFlagSet("freeze-dry", flag.ExitOnError)
	apply := fs.Bool("apply", false, "remove regenerable envs from idle worktrees")
	worktree := fs.String("worktree", "", "target one specific worktree path")
	idleDays := fs.Int("idle-days", 5, "minimum idle days before freeze-drying")
	asJSON := fs.Bool("json", false, "output JSON")
	_ = fs.Parse(args)

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	res, err := ops.FreezeDry(cfg, ops.FreezeDryOptions{
		WorktreePath: *worktree,
		IdleDays:     *idleDays,
		Apply:        *apply,
	})
	if err != nil {
		return err
	}
	if *asJSON {
		return emitJSON(res)
	}
	mode := "DRY-RUN"
	if res.Apply {
		mode = "APPLIED"
	}
	fmt.Printf("Worktree Freeze-Dry [%s] (total est: %s | disk-wide free-space change: %s)\n",
		mode, fsutil.HumanBytes(res.TotalEstBytes), fsutil.HumanBytes(res.FreeSpaceDelta.DeltaBytes))
	for _, e := range res.Entries {
		if e.SkippedReason != "" {
			fmt.Printf("  SKIP  %s (%s)\n", e.Worktree, e.SkippedReason)
		} else {
			fmt.Printf("  %-8s %s  [%s] (%dd idle)\n", fsutil.HumanBytes(e.ReclaimedEst), e.Worktree, strings.Join(e.RemovedDirs, ", "), e.IdleDays)
		}
	}
	return nil
}

func cmdCompost(args []string) error {
	fs := flag.NewFlagSet("compost", flag.ExitOnError)
	apply := fs.Bool("apply", false, "create verified .tar.zst archive and remove uncompressed original")
	asJSON := fs.Bool("json", false, "output JSON")
	_ = fs.Parse(args)

	if fs.NArg() != 1 {
		return fmt.Errorf("usage: spaceguard compost <directory> [--apply]")
	}
	res, err := ops.Compost(fs.Arg(0), *apply)
	if err != nil {
		return err
	}
	if *asJSON {
		return emitJSON(res)
	}
	mode := "DRY-RUN"
	if res.Apply {
		mode = "APPLIED"
	}
	r := res.Receipt
	fmt.Printf("zstd Compost [%s]\n", mode)
	fmt.Printf("  Source:  %s (%s, %d files)\n", r.OriginalPath, fsutil.HumanBytes(r.OriginalPhysical), r.FileCount)
	fmt.Printf("  Archive: %s (%s, %.1fx ratio)\n", r.ArchivePath, fsutil.HumanBytes(r.ArchiveBytes), r.Ratio)
	fmt.Printf("  Restore: %s\n", r.RestoreCommand)
	if res.Apply {
		fmt.Printf("  Disk-wide free-space change: %s\n", fsutil.HumanBytes(res.FreeSpaceDelta.DeltaBytes))
	}
	return nil
}

func cmdUncompost(args []string) error {
	fs := flag.NewFlagSet("uncompost", flag.ExitOnError)
	removeArchive := fs.Bool("remove-archive", false, "delete .tar.zst after successful restore")
	_ = fs.Parse(args)
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: spaceguard uncompost <file.tar.zst> [--remove-archive]")
	}
	restored, err := ops.Uncompost(fs.Arg(0), *removeArchive)
	if err != nil {
		return err
	}
	fmt.Printf("Restored: %s\n", restored)
	return nil
}

func cmdPruneGit(args []string) error {
	fs := flag.NewFlagSet("prune-git", flag.ExitOnError)
	apply := fs.Bool("apply", false, "delete aborted tmp_pack_*/tmp_obj_* garbage files")
	asJSON := fs.Bool("json", false, "output JSON")
	_ = fs.Parse(args)
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: spaceguard prune-git <repo-path> [--apply]")
	}
	res, err := ops.PruneGit(fs.Arg(0), *apply)
	if err != nil {
		return err
	}
	if *asJSON {
		return emitJSON(res)
	}
	mode := "DRY-RUN"
	if res.Apply {
		mode = "APPLIED"
	}
	fmt.Printf("Prune Git [%s] %s\n", mode, res.Repo)
	fmt.Printf("  Aborted tmp garbage: %d files (%s) | Pack store: %s | Codex refs: %d | T3 refs: %d\n",
		len(res.GarbageFiles), fsutil.HumanBytes(res.GarbageBytes), fsutil.HumanBytes(res.PackBytes), res.CodexRefs, res.T3Refs)
	for _, s := range res.NextSteps {
		fmt.Printf("  Note: %s\n", s)
	}
	return nil
}

func cmdNightly(args []string) error {
	fs := flag.NewFlagSet("nightly", flag.ExitOnError)
	apply := fs.Bool("apply", false, "apply all 4 lossless operations")
	estimate := fs.Int64("displayed-estimate-bytes", -1, "estimate from the menu bar at click time")
	asJSON := fs.Bool("json", false, "output JSON")
	_ = fs.Parse(args)

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	var displayed *int64
	if *estimate >= 0 {
		displayed = estimate
	}
	rec, err := ops.RunNightly(cfg, *apply, displayed)
	if err != nil {
		return err
	}
	if *asJSON {
		return emitJSON(rec)
	}
	mode := "DRY-RUN"
	if rec.Apply {
		mode = "APPLIED"
	}
	compCount := rec.Compress.CompressedFiles
	if !rec.Apply {
		compCount = rec.Compress.CandidateFiles
	}
	fmt.Printf("SpaceGuard Nightly Lossless Run [%s]\n", mode)
	fmt.Printf("  1. APFS Dedupe:   %d files (~%s, %d already cloned)\n", rec.Dedupe.FilesDeduped, fsutil.HumanBytes(rec.Dedupe.EstimatedSave), rec.Dedupe.AlreadyCloned)
	if rec.Dedupe.SkippedUnknown > 0 {
		fmt.Printf("     Unknown APFS storage: %d skipped\n", rec.Dedupe.SkippedUnknown)
	}
	fmt.Printf("  2. APFS Compress: %d files (~%s)\n", compCount, fsutil.HumanBytes(rec.Compress.SavedPhysBytes))
	fmt.Printf("  3. Freeze-Dry:    %d worktrees (~%s)\n", len(rec.FreezeDry.Entries), fsutil.HumanBytes(rec.FreezeDry.TotalEstBytes))
	fmt.Printf("  4. zstd Compost:  %d cold folders", len(rec.Composted))
	if len(rec.CompostErrors) > 0 {
		fmt.Printf(" (%d skipped/errors)", len(rec.CompostErrors))
	}
	fmt.Println()
	for _, ce := range rec.CompostErrors {
		fmt.Printf("     compost note: %s\n", ce)
	}
	if rec.GitTmpCleaned > 0 {
		fmt.Printf("  5. Git tmp clean: %d files (%s)\n", rec.GitTmpCleaned, fsutil.HumanBytes(rec.GitTmpBytes))
	}
	if rec.Apply {
		fmt.Printf("  Pre-run estimate: ~%s | File savings (excluding dedupe): %s\n", fsutil.HumanBytes(*rec.PreRunEstimate), fsutil.HumanBytes(*rec.FileSavings))
	}
	fmt.Printf("  Disk-wide free-space change: %s\n", fsutil.HumanBytes(rec.FreeSpaceDelta.DeltaBytes))
	return nil
}

func cmdBallast(args []string) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	action := "status"
	if len(args) > 0 {
		action = args[0]
		args = args[1:]
	}
	switch action {
	case "status":
		st := ops.GetBallastStatus(cfg)
		if !st.Exists {
			fmt.Printf("Ballast: not created (%s)\n", st.Path)
		} else {
			fmt.Printf("Ballast: active %s (%s)\n", fsutil.HumanBytes(st.PhysicalBytes), st.Path)
		}
	case "create":
		fs := flag.NewFlagSet("ballast create", flag.ExitOnError)
		sizeStr := fs.String("size", "15G", "ballast size")
		_ = fs.Parse(args)
		sz, err := fsutil.ParseSize(*sizeStr)
		if err != nil {
			return err
		}
		st, err := ops.CreateBallast(cfg, sz)
		if err != nil {
			return err
		}
		fmt.Printf("Ballast created: %s at %s\n", fsutil.HumanBytes(st.PhysicalBytes), st.Path)
	case "release":
		delta, err := ops.ReleaseBallast(cfg)
		if err != nil {
			return err
		}
		fmt.Printf("Ballast released. Disk-wide free-space change: %s\n", fsutil.HumanBytes(delta.DeltaBytes))
	default:
		return fmt.Errorf("usage: spaceguard ballast [status|create --size 15G|release]")
	}
	return nil
}

func cmdDaemon(args []string) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	action := "status"
	if len(args) > 0 {
		action = args[0]
		args = args[1:]
	}
	switch action {
	case "status":
		return emitJSON(daemon.Status())
	case "install":
		fs := flag.NewFlagSet("daemon install", flag.ExitOnError)
		apply := fs.Bool("apply", false, "write and load launchd plists")
		nightlyOnly := fs.Bool("nightly-only", false, "only install the 03:15 nightly lossless plist")
		watchOnly := fs.Bool("watch-only", false, "only install the 5m watch-tick plist (spike alerts & xattr birth certs)")
		_ = fs.Parse(args)
		comp := "all"
		if *nightlyOnly {
			comp = "nightly"
		} else if *watchOnly {
			comp = "watch"
		}
		actions, err := daemon.InstallComponent(cfg, comp, *apply)
		if err != nil {
			return err
		}
		for _, a := range actions {
			fmt.Println(a)
		}
	case "uninstall":
		fs := flag.NewFlagSet("daemon uninstall", flag.ExitOnError)
		nightlyOnly := fs.Bool("nightly-only", false, "only uninstall the nightly plist")
		watchOnly := fs.Bool("watch-only", false, "only uninstall the watch-tick plist")
		_ = fs.Parse(args)
		comp := "all"
		if *nightlyOnly {
			comp = "nightly"
		} else if *watchOnly {
			comp = "watch"
		}
		actions, err := daemon.UninstallComponent(comp)
		if err != nil {
			return err
		}
		for _, a := range actions {
			fmt.Println(a)
		}
	default:
		return fmt.Errorf("usage: spaceguard daemon [status|install --apply|uninstall]")
	}
	return nil
}

func cmdMenubar(args []string) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	action := "status"
	if len(args) > 0 {
		action = args[0]
		args = args[1:]
	}
	switch action {
	case "snapshot":
		snap, err := menubar.BuildSnapshot(cfg)
		if err != nil {
			return err
		}
		return emitJSON(snap)
	case "status":
		return emitJSON(menubar.Status())
	case "install":
		fs := flag.NewFlagSet("menubar install", flag.ExitOnError)
		apply := fs.Bool("apply", false, "compile, sign, install, and launch SpaceGuardMenu.app")
		_ = fs.Parse(args)
		actions, err := menubar.Install(*apply, version)
		if err != nil {
			return err
		}
		for _, a := range actions {
			fmt.Println(a)
		}
	case "uninstall":
		actions, err := menubar.Uninstall()
		if err != nil {
			return err
		}
		for _, a := range actions {
			fmt.Println(a)
		}
	default:
		return fmt.Errorf("usage: spaceguard menubar [snapshot|status|install --apply|uninstall]")
	}
	return nil
}

func cmdIgnore(args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: spaceguard ignore <path>")
	}
	abs, err := filepath.Abs(args[0])
	if err != nil {
		return err
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	for _, existing := range cfg.IgnorePaths {
		if filepath.Clean(existing) == filepath.Clean(abs) {
			fmt.Printf("Already ignored: %s\n", abs)
			return nil
		}
	}
	cfg.IgnorePaths = append(cfg.IgnorePaths, abs)
	if err := config.Save(cfg); err != nil {
		return err
	}
	fmt.Printf("Added to ignore_paths: %s (saved to %s)\n", abs, config.ConfigPath())
	return nil
}

func cmdClassify(args []string) error {
	if len(args) < 2 {
		return fmt.Errorf("usage: spaceguard classify <path> \"<short note>\"")
	}
	note := strings.Join(args[1:], " ")
	if err := scan.SaveClassification(args[0], note); err != nil {
		return err
	}
	fmt.Printf("Saved classification for %s -> %q (%s)\n", args[0], note, scan.ClassificationsPath())
	return nil
}

func cmdUpdate(args []string) error {
	fs := flag.NewFlagSet("update", flag.ExitOnError)
	_ = fs.Bool("check", true, "check GitHub Releases for a newer version")
	asJSON := fs.Bool("json", false, "output JSON")
	_ = fs.Parse(args)

	res := update.CheckIfDue(version, true)
	if *asJSON {
		return emitJSON(res)
	}
	if res.UpdateAvailable {
		fmt.Printf("Update available: v%s -> v%s\nRelease: %s\n", res.CurrentVersion, res.LatestVersion, res.ReleaseURL)
	} else if res.LatestVersion != "" {
		fmt.Printf("spaceguard v%s is up to date (latest: v%s)\n", res.CurrentVersion, res.LatestVersion)
	} else {
		fmt.Printf("spaceguard v%s (could not reach GitHub Releases; check https://github.com/%s/releases)\n", res.CurrentVersion, update.RepoSlug)
	}
	return nil
}

func cmdWatchTick() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	msg, err := daemon.WatchTick(cfg)
	if err != nil {
		return err
	}
	fmt.Println(msg)
	return nil
}
