package scan

import (
	"time"

	"github.com/wjayesh/spaceguard/internal/fsutil"
)

type SafetyTier string

const (
	TierLossless SafetyTier = "lossless" // Safe lossless: dedupe, APFS compress, idle freeze-dry, cold compost, git tmp garbage
	TierReview   SafetyTier = "review"   // Needs human decision: git pack pruning, dirty worktrees, permanent delete
	TierInfo     SafetyTier = "info"     // Informational / shared store baseline
)

type FindingKind string

const (
	KindRedundant   FindingKind = "redundant"   // Duplicate copies, aborted git tmp packs, lossless compression/dedupe savings
	KindRegenerable FindingKind = "regenerable" // Caches & build/test envs (.tox, .nox, node_modules, .venv, target/, DerivedData)
	KindUserData    FindingKind = "user_data"   // User/agent artifacts, outputs, transcripts, SQLite DBs (compost or review, not blindly freeable)
)

type Finding struct {
	ID             string            `json:"id"`
	Detector       string            `json:"detector"`
	Category       string            `json:"category"`
	Tier           SafetyTier        `json:"tier"`
	Kind           FindingKind       `json:"kind"`
	Path           string            `json:"path"`
	Repo           string            `json:"repo,omitempty"`
	Summary        string            `json:"summary"`
	RecommendedCmd string            `json:"recommended_cmd,omitempty"`
	LogicalBytes   int64             `json:"logical_bytes"`
	PhysicalBytes  int64             `json:"physical_bytes"`
	ExclusiveBytes int64             `json:"exclusive_bytes"`
	ReclaimableEst int64             `json:"reclaimable_est_bytes"`
	AgeDays        int               `json:"age_days"`
	BirthCert      *fsutil.BirthCert `json:"birth_cert,omitempty"`
	Note           string            `json:"note,omitempty"`
	Meta           map[string]any    `json:"meta,omitempty"`
}

type WorktreeInfo struct {
	Path               string   `json:"path"`
	MainRepo           string   `json:"main_repo"`
	LocationKind       string   `json:"location_kind"`
	Branch             string   `json:"branch"`
	Detached           bool     `json:"detached"`
	Merged             bool     `json:"merged,omitempty"`
	MergedInto         string   `json:"merged_into,omitempty"`
	DirtyFiles         int      `json:"dirty_files"`
	TotalPhysicalBytes int64    `json:"total_physical_bytes"`
	TotalLogicalBytes  int64    `json:"total_logical_bytes"`
	EnvBytes           int64    `json:"env_bytes"`
	EnvDirs            []string `json:"env_dirs,omitempty"`
	IdleDays           int      `json:"idle_days"`
	FreezeDryEligible  bool     `json:"freeze_dry_eligible"`
}

type GitBloatInfo struct {
	RepoPath            string   `json:"repo_path"`
	GitDirPhysicalBytes int64    `json:"git_dir_physical_bytes"`
	PackCount           int      `json:"pack_count"`
	PackBytes           int64    `json:"pack_bytes"`
	GarbageCount        int      `json:"garbage_count"`
	GarbageBytes        int64    `json:"garbage_bytes"`
	CodexCheckpointRefs int      `json:"codex_checkpoint_refs"`
	T3CheckpointRefs    int      `json:"t3_checkpoint_refs"`
	UnignoredLargeDirs  []string `json:"unignored_large_dirs,omitempty"`
	ExtraWorktrees      int      `json:"extra_worktrees"`
}

type DarkMatterItem struct {
	Path          string            `json:"path"`
	LogicalBytes  int64             `json:"logical_bytes"`
	PhysicalBytes int64             `json:"physical_bytes"`
	FileCount     int               `json:"file_count"`
	AgeDays       int               `json:"age_days"`
	BirthCert     *fsutil.BirthCert `json:"birth_cert,omitempty"`
	Note          string            `json:"note,omitempty"`
	Reason        string            `json:"reason"`
}

type APFSSnapshotInfo struct {
	Name      string `json:"name"`
	UUID      string `json:"uuid,omitempty"`
	XID       int64  `json:"xid,omitempty"`
	Mount     string `json:"mount"`
	Source    string `json:"source"` // "time_machine", "os_update", "apfs"
	Purgeable bool   `json:"purgeable"`
	CreatedAt string `json:"created_at,omitempty"`
	AgeHours  int    `json:"age_hours,omitempty"`
}

type SummaryStats struct {
	TotalFindings          int   `json:"total_findings"`
	TotalWorktrees         int   `json:"total_worktrees"`
	MergedWorktreeCount    int   `json:"merged_worktree_count,omitempty"`
	FreezeDryEligibleCount int   `json:"freeze_dry_eligible_count"`
	LocalSnapshotCount     int   `json:"local_snapshot_count,omitempty"`
	TotalLogicalBytes      int64 `json:"total_logical_bytes"`
	TotalPhysicalBytes     int64 `json:"total_physical_bytes"`
	SafeFreeableEstBytes   int64 `json:"safe_freeable_est_bytes"`
	ReviewOnDiskBytes      int64 `json:"review_on_disk_bytes"`
	DarkMatterOnDiskBytes  int64 `json:"dark_matter_on_disk_bytes"`
	// Backwards-compatible aliases kept in sync for menu bar & scripts
	LosslessReclaimableEst int64 `json:"lossless_reclaimable_est_bytes"`
	ReviewReclaimableEst   int64 `json:"review_reclaimable_est_bytes"`
	DarkMatterPhysical     int64 `json:"dark_matter_physical_bytes"`
}

// DarkMatter sits right after Summary so JSON truncation never clips it.
type ScanReport struct {
	GeneratedAt    time.Time          `json:"generated_at"`
	DurationMs     int64              `json:"duration_ms"`
	Disk           fsutil.DiskStats   `json:"disk"`
	Summary        SummaryStats       `json:"summary"`
	LocalSnapshots []APFSSnapshotInfo `json:"local_snapshots,omitempty"`
	DarkMatter     []DarkMatterItem   `json:"dark_matter"`
	Findings       []Finding          `json:"findings"`
	Worktrees      []WorktreeInfo     `json:"worktrees"`
	GitRepos       []GitBloatInfo     `json:"git_repos"`
}
