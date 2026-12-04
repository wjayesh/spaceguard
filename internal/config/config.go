package config

import (
	"encoding/json"
	"os"
	"path/filepath"
)

type Config struct {
	ScanRoots        []string `json:"scan_roots"`
	AgentStateRoots  []string `json:"agent_state_roots"`
	IgnorePaths      []string `json:"ignore_paths,omitempty"`
	CompostDir       string   `json:"compost_dir"`
	ScratchDir       string   `json:"scratch_dir"`
	BallastPath      string   `json:"ballast_path"`
	DedupeColdMins   int      `json:"dedupe_cold_mins"`
	DedupeMinBytes   int64    `json:"dedupe_min_bytes"`
	CompressColdDays int      `json:"compress_cold_days"`
	FreezeDryDays    int      `json:"freeze_dry_days"`
	CompostColdDays  int      `json:"compost_cold_days"`
	DarkMatterMinMB  int64    `json:"dark_matter_min_mb"`
	SpikeAlertGB     float64  `json:"spike_alert_gb"`
	WatchIntervalSec int      `json:"watch_interval_sec"`
	NightlyHour      int      `json:"nightly_hour"`
	NightlyMinute    int      `json:"nightly_minute"`
}

func HomeDir() string {
	h, err := os.UserHomeDir()
	if err != nil {
		return os.Getenv("HOME")
	}
	return h
}

func ConfigDir() string {
	return filepath.Join(HomeDir(), ".config", "spaceguard")
}

func ConfigPath() string {
	return filepath.Join(ConfigDir(), "config.json")
}

func StateDir() string {
	return filepath.Join(HomeDir(), ".local", "share", "spaceguard")
}

func Default() Config {
	home := HomeDir()
	// Auto-detect common repo roots that exist on this machine.
	candidates := []string{
		filepath.Join(home, "apps"),
		filepath.Join(home, "Developer"),
		filepath.Join(home, "Projects"),
		filepath.Join(home, "code"),
		filepath.Join(home, "repos"),
		filepath.Join(home, "src"),
	}
	var roots []string
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && st.IsDir() {
			roots = append(roots, c)
		}
	}
	if len(roots) == 0 {
		roots = []string{filepath.Join(home, "apps")}
	}

	return Config{
		ScanRoots: roots,
		AgentStateRoots: []string{
			filepath.Join(home, ".codex"),
			filepath.Join(home, ".claude"),
			filepath.Join(home, ".t3"),
			filepath.Join(home, ".cursor"),
			filepath.Join(home, ".worktrees"),
			filepath.Join(home, ".fx"),
		},
		CompostDir:       filepath.Join(StateDir(), "compost"),
		ScratchDir:       filepath.Join(home, ".agent-scratch"),
		BallastPath:      filepath.Join(StateDir(), "ballast.bin"),
		DedupeColdMins:   10,
		DedupeMinBytes:   1 << 20, // 1 MiB
		CompressColdDays: 7,
		FreezeDryDays:    5,
		CompostColdDays:  14,
		DarkMatterMinMB:  500,
		SpikeAlertGB:     3.0,
		WatchIntervalSec: 300,
		NightlyHour:      3,
		NightlyMinute:    15,
	}
}

func Load() (Config, error) {
	cfg := Default()
	data, err := os.ReadFile(ConfigPath())
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return cfg, err
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return cfg, err
	}
	return cfg, nil
}

func Save(cfg Config) error {
	if err := os.MkdirAll(ConfigDir(), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return os.WriteFile(ConfigPath(), data, 0o644)
}
