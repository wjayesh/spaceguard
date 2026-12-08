package daemon

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/wjayesh/spaceguard/internal/config"
	"github.com/wjayesh/spaceguard/internal/fsutil"
	"github.com/wjayesh/spaceguard/internal/scan"
)

const (
	NightlyLabel = "dev.spaceguard.nightly"
	WatchLabel   = "dev.spaceguard.watch"
)

func launchAgentsDir() string {
	return filepath.Join(config.HomeDir(), "Library", "LaunchAgents")
}

func NightlyPlistPath() string {
	return filepath.Join(launchAgentsDir(), NightlyLabel+".plist")
}

func WatchPlistPath() string {
	return filepath.Join(launchAgentsDir(), WatchLabel+".plist")
}

func FreeHistoryPath() string {
	return filepath.Join(config.StateDir(), "free_history.jsonl")
}

func LastAlertPath() string {
	return filepath.Join(config.StateDir(), "last_alert.json")
}

type FreeHistoryPoint struct {
	Timestamp  time.Time `json:"t"`
	AvailBytes uint64    `json:"avail"`
}

type SpikeAlert struct {
	Timestamp    time.Time `json:"timestamp"`
	DroppedBytes uint64    `json:"dropped_bytes"`
	Elapsed      string    `json:"elapsed"`
	AvailBytes   uint64    `json:"avail_bytes"`
}

func binaryPath() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(exe)
}

func renderNightlyPlist(bin string, cfg config.Config) string {
	logDir := filepath.Join(config.StateDir(), "logs")
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>%s</string>
  <key>ProgramArguments</key>
  <array>
    <string>%s</string>
    <string>nightly</string>
    <string>--apply</string>
  </array>
  <key>StartCalendarInterval</key>
  <dict>
    <key>Hour</key>
    <integer>%d</integer>
    <key>Minute</key>
    <integer>%d</integer>
  </dict>
  <key>EnvironmentVariables</key>
  <dict>
    <key>PATH</key>
    <string>/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin</string>
  </dict>
  <key>LowPriorityIO</key>
  <true/>
  <key>Nice</key>
  <integer>10</integer>
  <key>StandardOutPath</key>
  <string>%s/nightly.out.log</string>
  <key>StandardErrorPath</key>
  <string>%s/nightly.err.log</string>
</dict>
</plist>
`, NightlyLabel, bin, cfg.NightlyHour, cfg.NightlyMinute, logDir, logDir)
}

func renderWatchPlist(bin string, cfg config.Config) string {
	logDir := filepath.Join(config.StateDir(), "logs")
	interval := cfg.WatchIntervalSec
	if interval < 60 {
		interval = 300
	}
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>%s</string>
  <key>ProgramArguments</key>
  <array>
    <string>%s</string>
    <string>watch-tick</string>
  </array>
  <key>StartInterval</key>
  <integer>%d</integer>
  <key>EnvironmentVariables</key>
  <dict>
    <key>PATH</key>
    <string>/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin</string>
  </dict>
  <key>LowPriorityIO</key>
  <true/>
  <key>Nice</key>
  <integer>10</integer>
  <key>StandardOutPath</key>
  <string>%s/watch.out.log</string>
  <key>StandardErrorPath</key>
  <string>%s/watch.err.log</string>
</dict>
</plist>
`, WatchLabel, bin, interval, logDir, logDir)
}

func Install(cfg config.Config, apply bool) ([]string, error) {
	return InstallComponent(cfg, "all", apply)
}

// InstallComponent installs "all", "nightly", or "watch".
func InstallComponent(cfg config.Config, component string, apply bool) ([]string, error) {
	bin, err := binaryPath()
	if err != nil {
		return nil, err
	}
	doNightly := component == "all" || component == "nightly"
	doWatch := component == "all" || component == "watch"

	var actions []string
	if !apply {
		if doNightly {
			actions = append(actions, fmt.Sprintf("Would write %s (runs `%s nightly --apply` daily at %02d:%02d)", NightlyPlistPath(), bin, cfg.NightlyHour, cfg.NightlyMinute))
		}
		if doWatch {
			actions = append(actions, fmt.Sprintf("Would write %s (runs `%s watch-tick` every %ds for spike alerts & birth certs)", WatchPlistPath(), bin, cfg.WatchIntervalSec))
		}
		actions = append(actions, "Re-run with --apply to install and load via launchctl.")
		return actions, nil
	}

	logDir := filepath.Join(config.StateDir(), "logs")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(launchAgentsDir(), 0o755); err != nil {
		return nil, err
	}

	var plists []string
	if doNightly {
		if err := os.WriteFile(NightlyPlistPath(), []byte(renderNightlyPlist(bin, cfg)), 0o644); err != nil {
			return nil, err
		}
		plists = append(plists, NightlyPlistPath())
	}
	if doWatch {
		if err := os.WriteFile(WatchPlistPath(), []byte(renderWatchPlist(bin, cfg)), 0o644); err != nil {
			return nil, err
		}
		plists = append(plists, WatchPlistPath())
	}

	uid := fmt.Sprintf("gui/%d", os.Getuid())
	for _, plist := range plists {
		_ = exec.Command("launchctl", "bootout", uid, plist).Run()
		if out, err := exec.Command("launchctl", "bootstrap", uid, plist).CombinedOutput(); err != nil {
			actions = append(actions, fmt.Sprintf("Wrote %s (launchctl bootstrap warning: %s)", plist, strings.TrimSpace(string(out))))
		} else {
			actions = append(actions, fmt.Sprintf("Installed and loaded %s", plist))
		}
	}
	return actions, nil
}

func Uninstall() ([]string, error) {
	return UninstallComponent("all")
}

func UninstallComponent(component string) ([]string, error) {
	uid := fmt.Sprintf("gui/%d", os.Getuid())
	var plists []string
	if component == "all" || component == "nightly" {
		plists = append(plists, NightlyPlistPath())
	}
	if component == "all" || component == "watch" {
		plists = append(plists, WatchPlistPath())
	}
	var actions []string
	for _, plist := range plists {
		_ = exec.Command("launchctl", "bootout", uid, plist).Run()
		if err := os.Remove(plist); err == nil {
			actions = append(actions, fmt.Sprintf("Unloaded and removed %s", plist))
		}
	}
	if len(actions) == 0 {
		actions = append(actions, "No matching SpaceGuard launchd agents were installed.")
	}
	return actions, nil
}

type DaemonStatus struct {
	NightlyInstalled bool   `json:"nightly_installed"`
	WatchInstalled   bool   `json:"watch_installed"`
	NightlyPlist     string `json:"nightly_plist"`
	WatchPlist       string `json:"watch_plist"`
}

func Status() DaemonStatus {
	_, errN := os.Stat(NightlyPlistPath())
	_, errW := os.Stat(WatchPlistPath())
	return DaemonStatus{
		NightlyInstalled: errN == nil,
		WatchInstalled:   errW == nil,
		NightlyPlist:     NightlyPlistPath(),
		WatchPlist:       WatchPlistPath(),
	}
}

type watchSnapshot struct {
	Timestamp  time.Time        `json:"timestamp"`
	AvailBytes uint64           `json:"avail_bytes"`
	DirSizes   map[string]int64 `json:"dir_sizes"`
}

// WatchTick performs one lightweight read-only pass:
// 1. Appends free space point to free_history.jsonl (7-day cap) for sparkline & runway.
// 2. Alerts via macOS notification & records last_alert.json on rapid drop (>= SpikeAlertGB).
// 3. Stamps cheap xattr birth certificates on newly observed >50 MB directories in scan roots.
func WatchTick(cfg config.Config) (string, error) {
	snapPath := filepath.Join(config.StateDir(), "watch_snapshot.json")
	_ = os.MkdirAll(config.StateDir(), 0o755)

	var prev watchSnapshot
	if b, err := os.ReadFile(snapPath); err == nil {
		_ = json.Unmarshal(b, &prev)
	}

	disk, err := fsutil.GetDiskStats(config.HomeDir())
	if err != nil {
		return "", err
	}

	now := time.Now().UTC()
	appendFreeHistory(FreeHistoryPoint{Timestamp: now, AvailBytes: disk.AvailBytes})

	curr := watchSnapshot{
		Timestamp:  now,
		AvailBytes: disk.AvailBytes,
		DirSizes:   map[string]int64{},
	}

	repos := scan.DiscoverMainRepos(cfg.ScanRoots)
	stamped := 0
	for _, repo := range repos {
		for _, sub := range []string{"output", "outputs", ".artifacts", "run-artifacts", "final-reports"} {
			artDir := filepath.Join(repo, sub)
			entries, err := os.ReadDir(artDir)
			if err != nil {
				continue
			}
			for _, e := range entries {
				if !e.IsDir() {
					continue
				}
				p := filepath.Join(artDir, e.Name())
				if fsutil.ReadBirthCert(p) != nil {
					continue
				}
				u := fsutil.MeasureDir(p)
				if u.PhysicalBytes >= 50<<20 {
					branch := ""
					if out, err := exec.Command("git", "-C", repo, "rev-parse", "--abbrev-ref", "HEAD").Output(); err == nil {
						branch = strings.TrimSpace(string(out))
					}
					_ = fsutil.WriteBirthCert(p, fsutil.BirthCert{
						Actor:   "detected-by-watch",
						Repo:    filepath.Base(repo),
						Branch:  branch,
						Created: now.Format("2006-01-02"),
					})
					stamped++
				}
			}
		}
	}

	msg := fmt.Sprintf("free=%s stamped=%d", fsutil.HumanUintBytes(disk.AvailBytes), stamped)
	if !prev.Timestamp.IsZero() && prev.AvailBytes > disk.AvailBytes {
		droppedBytes := prev.AvailBytes - disk.AvailBytes
		droppedGB := float64(droppedBytes) / float64(1<<30)
		threshold := cfg.SpikeAlertGB
		if threshold <= 0 {
			threshold = 3.0
		}
		if droppedGB >= threshold {
			elapsed := time.Since(prev.Timestamp).Round(time.Minute)
			if elapsed < time.Minute {
				elapsed = time.Minute
			}
			alert := SpikeAlert{
				Timestamp:    now,
				DroppedBytes: droppedBytes,
				Elapsed:      elapsed.String(),
				AvailBytes:   disk.AvailBytes,
			}
			if b, err := json.MarshalIndent(alert, "", "  "); err == nil {
				_ = os.WriteFile(LastAlertPath(), append(b, '\n'), 0o644)
			}
			notify("SpaceGuard: Rapid Disk Drop", fmt.Sprintf("Lost %s in %s (%s free). Open SpaceGuard to inspect.", fsutil.HumanUintBytes(droppedBytes), elapsed, fsutil.HumanUintBytes(disk.AvailBytes)))
			msg += fmt.Sprintf(" ALERT(-%s)", fsutil.HumanUintBytes(droppedBytes))
		}
	}

	if data, err := json.MarshalIndent(curr, "", "  "); err == nil {
		_ = os.WriteFile(snapPath, data, 0o644)
	}
	return msg, nil
}

func appendFreeHistory(pt FreeHistoryPoint) {
	path := FreeHistoryPath()
	cutoff := time.Now().UTC().Add(-7 * 24 * time.Hour)
	var kept []FreeHistoryPoint
	if f, err := os.Open(path); err == nil {
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			var p FreeHistoryPoint
			if err := json.Unmarshal(sc.Bytes(), &p); err == nil && p.Timestamp.After(cutoff) {
				kept = append(kept, p)
			}
		}
		_ = f.Close()
	}
	kept = append(kept, pt)

	tmp := path + ".tmp"
	out, err := os.Create(tmp)
	if err != nil {
		return
	}
	for _, p := range kept {
		if b, err := json.Marshal(p); err == nil {
			_, _ = out.Write(append(b, '\n'))
		}
	}
	_ = out.Close()
	_ = os.Rename(tmp, path)
}

func ReadFreeHistory() []FreeHistoryPoint {
	f, err := os.Open(FreeHistoryPath())
	if err != nil {
		return nil
	}
	defer f.Close()
	var pts []FreeHistoryPoint
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var p FreeHistoryPoint
		if err := json.Unmarshal(sc.Bytes(), &p); err == nil {
			pts = append(pts, p)
		}
	}
	return pts
}

func ReadLastAlert() *SpikeAlert {
	b, err := os.ReadFile(LastAlertPath())
	if err != nil {
		return nil
	}
	var a SpikeAlert
	if err := json.Unmarshal(b, &a); err != nil {
		return nil
	}
	return &a
}

func notify(title, body string) {
	script := fmt.Sprintf(`display notification %q with title %q`, body, title)
	_ = exec.Command("osascript", "-e", script).Run()
}
