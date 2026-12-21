package menubar

import (
	"bufio"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/wjayesh/spaceguard/internal/config"
	"github.com/wjayesh/spaceguard/internal/daemon"
	"github.com/wjayesh/spaceguard/internal/fsutil"
	"github.com/wjayesh/spaceguard/internal/ops"
	"github.com/wjayesh/spaceguard/internal/scan"
)

const auditPromptText = `Run ` + "`spaceguard scan --json`" + ` using the spaceguard skill. Inspect any dark_matter folders to identify what created them, present a clear visual breakdown of lossless vs. reviewable space, and wait for my approval before applying any destructive cleanup.`

type DiskSnapshot struct {
	AvailBytes  uint64  `json:"avail_bytes"`
	TotalBytes  uint64  `json:"total_bytes"`
	UsedPct     float64 `json:"used_pct"`
	AvailShort  string  `json:"avail_short"`  // e.g. "8.9G" or "68G"
	AvailNumber string  `json:"avail_number"` // e.g. "8.9" or "68.2"
	AvailUnit   string  `json:"avail_unit"`   // e.g. "GB"
	Subtitle    string  `json:"subtitle"`     // e.g. "of 460 GB · 98% used"
}

type SpikeSnapshot struct {
	Title  string `json:"title"`
	Detail string `json:"detail"`
	Prompt string `json:"prompt"`
}

type ReceiptBreakdown struct {
	DedupeLabel    string `json:"dedupe_label"`
	CompressLabel  string `json:"compress_label"`
	FreezeDryLabel string `json:"freeze_dry_label"`
	CompostLabel   string `json:"compost_label"`
}

type ReceiptSnapshot struct {
	Headline  string           `json:"headline"`
	Subtitle  string           `json:"subtitle"`
	Breakdown ReceiptBreakdown `json:"breakdown"`
}

type ItemSnapshot struct {
	ID             string `json:"id"`
	Title          string `json:"title"`
	Subtitle       string `json:"subtitle"`
	SizeLabel      string `json:"size_label"`
	PhysicalBytes  int64  `json:"physical_bytes"`
	Category       string `json:"category"` // review, dark_matter, lossless
	Icon           string `json:"icon"`     // SF Symbol name
	IsDarkMatter   bool   `json:"is_dark_matter"`
	Path           string `json:"path"`
	Summary        string `json:"summary"`
	RecommendedCmd string `json:"recommended_cmd"`
	BirthCertLabel string `json:"birth_cert_label"`
	Prompt         string `json:"prompt"`
}

type BallastSnapshot struct {
	Exists    bool   `json:"exists"`
	SizeLabel string `json:"size_label"`
	Path      string `json:"path"`
}

type Snapshot struct {
	GeneratedAt        time.Time        `json:"generated_at"`
	State              string           `json:"state"` // healthy, warning, critical
	Disk               DiskSnapshot     `json:"disk"`
	Sparkline          []float64        `json:"sparkline"`
	Delta24hLabel      string           `json:"delta_24h_label"`
	RunwayLabel        string           `json:"runway_label"`
	Spike              *SpikeSnapshot   `json:"spike,omitempty"`
	LastReceipt        *ReceiptSnapshot `json:"last_receipt,omitempty"`
	TopItems           []ItemSnapshot   `json:"top_items"`
	AllReview          []ItemSnapshot   `json:"all_review"`
	AllDarkMatter      []ItemSnapshot   `json:"all_dark_matter"`
	AllLossless        []ItemSnapshot   `json:"all_lossless"`
	TotalAllCount      int              `json:"total_all_count"`
	ReviewableEstLabel string           `json:"reviewable_est_label"`
	LosslessEstBytes   int64            `json:"lossless_est_bytes"`
	LosslessEstLabel   string           `json:"lossless_est_label"`
	HasScan            bool             `json:"has_scan"`
	ScannedAgoLabel    string           `json:"scanned_ago_label"`
	AuditPrompt        string           `json:"audit_prompt"`
	Ballast            BallastSnapshot  `json:"ballast"`
	NightlyInstalled   bool             `json:"nightly_installed"`
	WatchInstalled     bool             `json:"watch_installed"`
	ConfigPath         string           `json:"config_path"`
	RunsPath           string           `json:"runs_path"`
}

func BuildSnapshot(cfg config.Config) (Snapshot, error) {
	disk, err := fsutil.GetDiskStats(config.HomeDir())
	if err != nil {
		disk, err = fsutil.GetDiskStats("/")
		if err != nil {
			return Snapshot{}, err
		}
	}

	availGiB := float64(disk.AvailBytes) / float64(1<<30)
	totalGiB := float64(disk.TotalBytes) / float64(1<<30)

	availShort := fmt.Sprintf("%.0fG", math.Round(availGiB))
	if availGiB < 10.0 {
		availShort = fmt.Sprintf("%.1fG", availGiB)
	}
	availNum := fmt.Sprintf("%.1f", availGiB)

	ds := DiskSnapshot{
		AvailBytes:  disk.AvailBytes,
		TotalBytes:  disk.TotalBytes,
		UsedPct:     disk.UsedPct,
		AvailShort:  availShort,
		AvailNumber: availNum,
		AvailUnit:   "GiB",
		Subtitle:    fmt.Sprintf("of %.0f GiB · %.0f%% used", totalGiB, disk.UsedPct),
	}

	// History, sparkline, 24h delta & runway
	hist := daemon.ReadFreeHistory()
	spark, deltaLabel, runwayLabel, runwayHours := computeTrend(hist, disk.AvailBytes)

	// State rules: Critical <10 GiB or runway <6h; Warning <25 GiB or runway <48h
	state := "healthy"
	if availGiB < 10.0 || (runwayHours > 0 && runwayHours < 6.0) {
		state = "critical"
	} else if availGiB < 25.0 || (runwayHours > 0 && runwayHours < 48.0) {
		state = "warning"
	}

	// Recent spike alert (< 30 min)
	var spike *SpikeSnapshot
	if alert := daemon.ReadLastAlert(); alert != nil && time.Since(alert.Timestamp) <= 30*time.Minute {
		spike = &SpikeSnapshot{
			Title:  fmt.Sprintf("Lost %s in %s", fsutil.HumanUintBytes(alert.DroppedBytes), alert.Elapsed),
			Detail: fmt.Sprintf("%s free right now", fsutil.HumanUintBytes(alert.AvailBytes)),
			Prompt: fmt.Sprintf("SpaceGuard detected a rapid disk drop: lost %s in %s (%s free). Run `spaceguard scan --json` using the spaceguard skill, find what is actively writing right now, and show me safe next steps before changing anything.", fsutil.HumanUintBytes(alert.DroppedBytes), alert.Elapsed, fsutil.HumanUintBytes(alert.AvailBytes)),
		}
	}

	// Last nightly receipt
	lastRec := readLastReceipt()

	// Load cached scan report (zero disk walk!)
	report, hasScan, _ := scan.LoadReport()
	var (
		allReview     []ItemSnapshot
		allDarkMatter []ItemSnapshot
		allLossless   []ItemSnapshot
	)

	if hasScan {
		seen := map[string]bool{}
		for _, f := range report.Findings {
			// Avoid showing duplicate rows for the exact same path
			key := f.Path + ":" + string(f.Tier)
			if seen[key] {
				continue
			}
			seen[key] = true
			item := findingToItem(f)
			switch f.Tier {
			case scan.TierReview:
				allReview = append(allReview, item)
			case scan.TierLossless:
				allLossless = append(allLossless, item)
			}
		}
		for _, dm := range report.DarkMatter {
			allDarkMatter = append(allDarkMatter, darkMatterToItem(dm))
		}
	}

	// Merge review + dark_matter for "Needs your call" top 3 (sorted by physical bytes desc)
	combined := make([]ItemSnapshot, 0, len(allReview)+len(allDarkMatter))
	combined = append(combined, allReview...)
	combined = append(combined, allDarkMatter...)
	sort.Slice(combined, func(i, j int) bool {
		return combined[i].PhysicalBytes > combined[j].PhysicalBytes
	})
	topItems := combined
	if len(topItems) > 3 {
		topItems = topItems[:3]
	}

	losslessLabel := "No estimate"
	scannedAgo := "Not scanned yet"
	if hasScan {
		losslessLabel = "~" + fsutil.HumanBytes(report.Summary.SafeFreeableEstBytes)
		scannedAgo = "Scanned " + humanAgo(report.GeneratedAt)
	}

	ballastSt := ops.GetBallastStatus(cfg)
	dSt := daemon.Status()

	return Snapshot{
		GeneratedAt:        time.Now().UTC(),
		State:              state,
		Disk:               ds,
		Sparkline:          spark,
		Delta24hLabel:      deltaLabel,
		RunwayLabel:        runwayLabel,
		Spike:              spike,
		LastReceipt:        lastRec,
		TopItems:           topItems,
		AllReview:          allReview,
		AllDarkMatter:      allDarkMatter,
		AllLossless:        allLossless,
		TotalAllCount:      len(allReview) + len(allDarkMatter) + len(allLossless),
		ReviewableEstLabel: fsutil.HumanBytes(report.Summary.ReviewOnDiskBytes) + " on disk",
		LosslessEstLabel:   losslessLabel,
		LosslessEstBytes:   report.Summary.SafeFreeableEstBytes,
		HasScan:            hasScan,
		ScannedAgoLabel:    scannedAgo,
		AuditPrompt:        auditPromptText,
		Ballast: BallastSnapshot{
			Exists:    ballastSt.Exists,
			SizeLabel: fsutil.HumanBytes(ballastSt.PhysicalBytes),
			Path:      ballastSt.Path,
		},
		NightlyInstalled: dSt.NightlyInstalled,
		WatchInstalled:   dSt.WatchInstalled,
		ConfigPath:       config.ConfigPath(),
		RunsPath:         filepath.Join(config.ConfigDir(), "runs.jsonl"),
	}, nil
}

func computeTrend(hist []daemon.FreeHistoryPoint, currentAvail uint64) ([]float64, string, string, float64) {
	cutoff := time.Now().UTC().Add(-24 * time.Hour)
	var recent []daemon.FreeHistoryPoint
	for _, p := range hist {
		if p.Timestamp.After(cutoff) {
			recent = append(recent, p)
		}
	}
	if len(recent) < 2 {
		return nil, "Learning trend…", "Runway: collecting data", -1
	}

	// Normalize sparkline points to [0, 1] (max 24 sampled points)
	pts := recent
	if len(pts) > 24 {
		step := float64(len(pts)-1) / 23.0
		sampled := make([]daemon.FreeHistoryPoint, 24)
		for i := 0; i < 24; i++ {
			sampled[i] = pts[int(math.Round(float64(i)*step))]
		}
		pts = sampled
	}
	minV, maxV := pts[0].AvailBytes, pts[0].AvailBytes
	for _, p := range pts {
		if p.AvailBytes < minV {
			minV = p.AvailBytes
		}
		if p.AvailBytes > maxV {
			maxV = p.AvailBytes
		}
	}
	spark := make([]float64, len(pts))
	span := float64(maxV - minV)
	for i, p := range pts {
		if span < 1 {
			spark[i] = 0.5
		} else {
			spark[i] = float64(p.AvailBytes-minV) / span
		}
	}

	oldest := recent[0]
	hours := time.Since(oldest.Timestamp).Hours()
	diff := int64(currentAvail) - int64(oldest.AvailBytes)

	var deltaLabel string
	if diff < 0 {
		deltaLabel = fmt.Sprintf("−%s in %s", fsutil.HumanBytes(-diff), formatWindow(hours))
	} else if diff > 0 {
		deltaLabel = fmt.Sprintf("+%s in %s", fsutil.HumanBytes(diff), formatWindow(hours))
	} else {
		deltaLabel = fmt.Sprintf("No change in %s", formatWindow(hours))
	}

	if hours < 0.5 || diff >= 0 {
		return spark, deltaLabel, "At this pace: stable", -1
	}
	burnPerHour := float64(-diff) / hours
	if burnPerHour < float64(1<<20) { // < 1 MiB/hr
		return spark, deltaLabel, "At this pace: full in 30+ days", -1
	}
	runwayHours := float64(currentAvail) / burnPerHour
	var runwayLabel string
	switch {
	case runwayHours < 1:
		runwayLabel = "At this pace: full in <1 h"
	case runwayHours < 48:
		runwayLabel = fmt.Sprintf("At this pace: full in ~%.0f h", math.Round(runwayHours))
	case runwayHours < 24*30:
		runwayLabel = fmt.Sprintf("At this pace: full in ~%.0f days", math.Round(runwayHours/24))
	default:
		runwayLabel = "At this pace: full in 30+ days"
	}
	return spark, deltaLabel, runwayLabel, runwayHours
}

func formatWindow(hours float64) string {
	if hours < 1.5 {
		m := int(math.Max(1, math.Round(hours*60)))
		return fmt.Sprintf("%dm", m)
	}
	if hours < 23 {
		return fmt.Sprintf("%.0fh", math.Round(hours))
	}
	return "24h"
}

func findingToItem(f scan.Finding) ItemSnapshot {
	title := shortDetectorTitle(f.Detector, f.Repo, f.Path)
	icon := detectorIcon(f.Detector)
	subtitle := compactSubtitle(f.Summary)
	if f.Note != "" {
		subtitle = compactSubtitle(f.Note + " · " + f.Summary)
	}
	sz := f.ExclusiveBytes
	if sz <= 0 {
		sz = f.PhysicalBytes
	}
	birth := formatBirthCert(f.BirthCert)
	prompt := buildItemPrompt(title, fsutil.HumanBytes(sz), f.Path, f.Summary, f.RecommendedCmd, birth)

	return ItemSnapshot{
		ID:             f.ID,
		Title:          title,
		Subtitle:       subtitle,
		SizeLabel:      fsutil.HumanBytes(sz),
		PhysicalBytes:  sz,
		Category:       string(f.Tier),
		Icon:           icon,
		IsDarkMatter:   false,
		Path:           f.Path,
		Summary:        f.Summary,
		RecommendedCmd: f.RecommendedCmd,
		BirthCertLabel: birth,
		Prompt:         prompt,
	}
}

func darkMatterToItem(dm scan.DarkMatterItem) ItemSnapshot {
	name := filepath.Base(dm.Path)
	sub := fmt.Sprintf("%d files · %dd untouched", dm.FileCount, dm.AgeDays)
	if dm.Note != "" {
		sub = compactSubtitle(dm.Note + " · " + sub)
	}
	birth := formatBirthCert(dm.BirthCert)
	prompt := buildItemPrompt(name+" (Dark Matter)", fsutil.HumanBytes(dm.PhysicalBytes), dm.Path, dm.Reason+" — "+sub, "Inspect contents and advise whether to compost, dedupe, or delete", birth)

	return ItemSnapshot{
		ID:             "darkmatter:" + dm.Path,
		Title:          name,
		Subtitle:       sub,
		SizeLabel:      fsutil.HumanBytes(dm.PhysicalBytes),
		PhysicalBytes:  dm.PhysicalBytes,
		Category:       "dark_matter",
		Icon:           "questionmark.folder",
		IsDarkMatter:   true,
		Path:           dm.Path,
		Summary:        dm.Reason,
		RecommendedCmd: "Ask your agent to inspect this unclassified folder",
		BirthCertLabel: birth,
		Prompt:         prompt,
	}
}

func buildItemPrompt(title, size, path, details, recCmd, birth string) string {
	var b strings.Builder
	b.WriteString("Use the spaceguard skill to inspect this item and help me decide what to do (dry-run first, apply nothing until I approve):\n")
	b.WriteString(fmt.Sprintf("- Item: %s (%s)\n", title, size))
	b.WriteString(fmt.Sprintf("- Path: %s\n", path))
	b.WriteString(fmt.Sprintf("- Details: %s\n", details))
	if recCmd != "" {
		b.WriteString(fmt.Sprintf("- Suggested check: %s\n", recCmd))
	}
	if birth != "" {
		b.WriteString(fmt.Sprintf("- Birth certificate: %s\n", birth))
	}
	return b.String()
}

func shortDetectorTitle(detector, repo, path string) string {
	base := filepath.Base(path)
	if repo != "" {
		switch detector {
		case "git-pack-bloat":
			return "Git pack bloat · " + repo
		case "git-checkpoint-trap":
			return "Unignored " + base + "/ · " + repo
		case "git-tmp-garbage":
			return "Aborted git temp · " + repo
		case "heartbeat-loop":
			return "Heartbeat loop · " + repo
		case "artifact-sprawl":
			return base + "/ · " + repo
		case "worktree-radar":
			return "Worktree · " + base
		case "worktree-merged":
			return "Merged worktree · " + base
		case "dev-env-cache":
			return base + " cache · " + repo
		case "contraband-in-output":
			return "Env in output · " + repo
		}
	}
	switch detector {
	case "shared-store":
		return base + " store"
	case "sqlite-bloat":
		return "SQLite · " + base
	case "agent-state":
		return "Agent state · " + base
	case "orphaned-transcripts":
		return "Orphaned Claude transcripts"
	case "apfs-snapshots":
		return "APFS local snapshots"
	default:
		return base
	}
}

func detectorIcon(detector string) string {
	switch detector {
	case "git-pack-bloat", "git-checkpoint-trap", "git-tmp-garbage":
		return "arrow.triangle.branch"
	case "heartbeat-loop":
		return "arrow.clockwise"
	case "apfs-snapshots":
		return "clock.arrow.circlepath"
	case "worktree-radar":
		return "folder.badge.gearshape"
	case "worktree-merged":
		return "arrow.triangle.merge"
	case "sqlite-bloat":
		return "cylinder.split.1x2"
	case "shared-store", "dev-env-cache", "contraband-in-output":
		return "shippingbox"
	case "agent-state", "orphaned-transcripts":
		return "text.bubble"
	default:
		return "doc.on.doc"
	}
}

func compactSubtitle(s string) string {
	if len(s) <= 68 {
		return s
	}
	return s[:65] + "…"
}

func formatBirthCert(bc *fsutil.BirthCert) string {
	if bc == nil {
		return ""
	}
	var parts []string
	if bc.Actor != "" {
		parts = append(parts, "actor="+bc.Actor)
	}
	if bc.Repo != "" {
		parts = append(parts, "repo="+bc.Repo)
	}
	if bc.Branch != "" {
		parts = append(parts, "branch="+bc.Branch)
	}
	if bc.Created != "" {
		parts = append(parts, "created="+bc.Created)
	}
	return strings.Join(parts, ", ")
}

func readLastReceipt() *ReceiptSnapshot {
	f, err := os.Open(filepath.Join(config.ConfigDir(), "runs.jsonl"))
	if err != nil {
		return nil
	}
	defer f.Close()
	var lastLine []byte
	sc := bufio.NewScanner(f)
	buf := make([]byte, 0, 64*1024)
	sc.Buffer(buf, 1024*1024)
	for sc.Scan() {
		if len(strings.TrimSpace(sc.Text())) > 0 {
			lastLine = append([]byte(nil), sc.Bytes()...)
		}
	}
	if len(lastLine) == 0 {
		return nil
	}
	var rec ops.NightlyReceipt
	if err := json.Unmarshal(lastLine, &rec); err != nil {
		return nil
	}
	disk := fsutil.HumanBytes(rec.FreeSpaceDelta.DeltaBytes)
	if rec.FreeSpaceDelta.DeltaBytes > 0 {
		disk = "+" + disk
	}
	headline := "Disk-wide change: " + disk
	subtitle := rec.Timestamp.Local().Format("15:04")
	if rec.FileSavings != nil {
		headline = "File savings: " + fsutil.HumanBytes(*rec.FileSavings) + " (excl. dedupe)"
		if rec.PreRunEstimate != nil {
			subtitle += " · Est. ~" + fsutil.HumanBytes(*rec.PreRunEstimate)
		}
		subtitle += " · Disk-wide " + disk
	} else {
		subtitle += " · File savings unavailable"
	}
	compostLabel := fmt.Sprintf("%d cold folders archived", len(rec.Composted))
	if len(rec.CompostErrors) > 0 {
		compostLabel = fmt.Sprintf("%d archived (%d skipped/err)", len(rec.Composted), len(rec.CompostErrors))
	}
	return &ReceiptSnapshot{
		Headline: headline,
		Subtitle: subtitle,
		Breakdown: ReceiptBreakdown{
			DedupeLabel:    fmt.Sprintf("%d files (~%s)", rec.Dedupe.FilesDeduped, fsutil.HumanBytes(rec.Dedupe.EstimatedSave)),
			CompressLabel:  fmt.Sprintf("%d files (~%s)", rec.Compress.CompressedFiles, fsutil.HumanBytes(rec.Compress.SavedPhysBytes)),
			FreezeDryLabel: fmt.Sprintf("%d worktrees (~%s)", len(rec.FreezeDry.Entries), fsutil.HumanBytes(rec.FreezeDry.TotalEstBytes)),
			CompostLabel:   compostLabel,
		},
	}
}

func humanAgo(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}
