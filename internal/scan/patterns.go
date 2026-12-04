package scan

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/wjayesh/spaceguard/internal/config"
	"github.com/wjayesh/spaceguard/internal/fsutil"
)

var timestampSuffixRe = regexp.MustCompile(`^([a-zA-Z0-9_.-]+?)[-_](20\d{6}(?:T\d{6}Z)?|\d{4}-\d{2}-\d{2}|\d{8,}|v\d+|retry\d+)$`)

// ScanBehaviorPatterns detects heartbeats, contraband envs in output dirs, cold artifact/repair dirs,
// multiplied dev envs, agent state bloat, SQLite DBs, and orphaned Claude project dirs.
func ScanBehaviorPatterns(cfg config.Config, mainRepos []string) ([]Finding, map[string]bool) {
	var findings []Finding
	claimed := map[string]bool{}

	// 1. Scan inside each main repo for:
	//    - Artifact/repair dirs (compost candidates when cold)
	//    - Repeating heartbeat/timestamped sibling series inside output/artifact dirs
	//    - Contraband node_modules / .venv inside output/artifact dirs
	//    - Oversized SQLite files inside .ao or repo root
	//    - Heavy .tox / .nox / .mypy_cache / node_modules / .venv
	for _, repo := range mainRepos {
		repoName := filepath.Base(repo)
		claimed[repo] = true

		// Check top-level suspect artifact dirs
		for _, sub := range suspectOutputDirs {
			p := filepath.Join(repo, sub)
			st, err := os.Stat(p)
			if err != nil || !st.IsDir() {
				continue
			}
			claimed[p] = true
			u := fsutil.MeasureDir(p)
			if u.PhysicalBytes < 100<<20 {
				continue
			}
			age := daysSince(u.NewestModTime)
			tier := TierReview
			rec := fmt.Sprintf("spaceguard dedupe %q && spaceguard compost %q", p, p)
			if age >= cfg.CompostColdDays {
				tier = TierLossless
				rec = fmt.Sprintf("spaceguard compost %q --apply", p)
			}
			findings = append(findings, Finding{
				ID:             "artifact-dir:" + p,
				Detector:       "artifact-sprawl",
				Category:       "artifacts",
				Tier:           tier,
				Path:           p,
				Repo:           repoName,
				Summary:        fmt.Sprintf("Artifact/output dir %s: %s physical (%s logical, %d files, %dd old)", sub, fsutil.HumanBytes(u.PhysicalBytes), fsutil.HumanBytes(u.LogicalBytes), u.FileCount, age),
				RecommendedCmd: rec,
				LogicalBytes:   u.LogicalBytes,
				PhysicalBytes:  u.PhysicalBytes,
				ReclaimableEst: int64(float64(u.PhysicalBytes) * 0.75),
				AgeDays:        age,
				BirthCert:      fsutil.ReadBirthCert(p),
			})

			// Look 1-2 levels deep for heartbeat/timestamped sibling loops AND contraband node_modules/.venv!
			findings = append(findings, detectLoopsAndContraband(p, repoName)...)
		}

		// Check heavy test/build caches (.tox, .nox, .mypy_cache, Rust target/) directly inside repo
		for _, cacheDir := range []string{".tox", ".nox", ".mypy_cache", "target"} {
			cp := filepath.Join(repo, cacheDir)
			// Only treat target/ as a Rust build dir if Cargo.toml exists beside it
			if cacheDir == "target" {
				if _, err := os.Stat(filepath.Join(repo, "Cargo.toml")); err != nil {
					continue
				}
			}
			if st, err := os.Lstat(cp); err == nil && st.IsDir() && st.Mode()&os.ModeSymlink == 0 {
				claimed[cp] = true
				u := fsutil.MeasureDir(cp)
				if u.PhysicalBytes >= 200<<20 {
					age := daysSince(u.NewestModTime)
					rec := fmt.Sprintf("Remove %q (regenerates on next test/typecheck)", cp)
					if cacheDir == "target" {
						rec = fmt.Sprintf("cargo clean --manifest-path %q", filepath.Join(repo, "Cargo.toml"))
					}
					findings = append(findings, Finding{
						ID:             "dev-cache:" + cp,
						Detector:       "dev-env-cache",
						Category:       "dev_envs",
						Tier:           TierLossless,
						Path:           cp,
						Repo:           repoName,
						Summary:        fmt.Sprintf("Regenerable %s cache (%s, %dd untouched)", cacheDir, fsutil.HumanBytes(u.PhysicalBytes), age),
						RecommendedCmd: rec,
						LogicalBytes:   u.LogicalBytes,
						PhysicalBytes:  u.PhysicalBytes,
						ReclaimableEst: u.PhysicalBytes,
						AgeDays:        age,
					})
				}
			}
		}
	}

	// 2. Scan Agent State roots (~/.codex, ~/.claude, ~/.t3, ~/.cursor, ~/.worktrees, ~/Library/Application Support)
	findings = append(findings, scanAgentState(cfg, claimed)...)

	// 3. Scan shared dev stores (pnpm, npm, OrbStack) as informational/reviewable baselines
	findings = append(findings, scanSharedStores(claimed)...)

	return findings, claimed
}

func detectLoopsAndContraband(artifactRoot, repoName string) []Finding {
	var out []Finding
	entries, err := os.ReadDir(artifactRoot)
	if err != nil {
		return nil
	}

	// Check both artifactRoot itself AND each 1st-level task subdir (e.g. output/review-run-20261104/heartbeat-*)
	checkParent := func(parent string) {
		kids, err := os.ReadDir(parent)
		if err != nil {
			return
		}
		groups := map[string][]string{}
		for _, k := range kids {
			if !k.IsDir() {
				continue
			}
			name := k.Name()
			full := filepath.Join(parent, name)

			// Contraband node_modules or .venv inside output/artifact dirs (no tracked manifest!)
			if name == "node_modules" || name == ".venv" || strings.HasSuffix(name, "-venv") {
				u := fsutil.MeasureDir(full)
				if u.PhysicalBytes >= 50<<20 {
					out = append(out, Finding{
						ID:             "contraband-env:" + full,
						Detector:       "contraband-in-output",
						Category:       "dev_envs",
						Tier:           TierLossless,
						Path:           full,
						Repo:           repoName,
						Summary:        fmt.Sprintf("Throwaway %s installed inside output dir (%s, %dd old)", name, fsutil.HumanBytes(u.PhysicalBytes), daysSince(u.NewestModTime)),
						RecommendedCmd: fmt.Sprintf("Remove throwaway env %q", full),
						LogicalBytes:   u.LogicalBytes,
						PhysicalBytes:  u.PhysicalBytes,
						ReclaimableEst: u.PhysicalBytes,
						AgeDays:        daysSince(u.NewestModTime),
					})
				}
				continue
			}

			if m := timestampSuffixRe.FindStringSubmatch(name); len(m) == 3 {
				prefix := m[1]
				groups[prefix] = append(groups[prefix], full)
			}
		}

		for prefix, dirs := range groups {
			if len(dirs) < 5 {
				continue
			}
			var totPhys, totLog int64
			for _, d := range dirs {
				u := fsutil.MeasureDir(d)
				totPhys += u.PhysicalBytes
				totLog += u.LogicalBytes
			}
			if totPhys < 150<<20 {
				continue
			}
			avg := totPhys / int64(len(dirs))
			// Flag the repeating loop with its measured size, but leave reclaimable savings unknown (0)
			// because similar folder names don't prove byte-identical contents — let dry-run estimate savings.
			out = append(out, Finding{
				ID:             fmt.Sprintf("loop-series:%s/%s-*", parent, prefix),
				Detector:       "heartbeat-loop",
				Category:       "loops",
				Tier:           TierReview,
				Path:           parent,
				Repo:           repoName,
				Summary:        fmt.Sprintf("Repeating sibling loop: %d '%s-*' dirs (~%s each, %s on disk)", len(dirs), prefix, fsutil.HumanBytes(avg), fsutil.HumanBytes(totPhys)),
				RecommendedCmd: fmt.Sprintf("spaceguard compost %q (dry-run) or prune keeping latest 3", parent),
				LogicalBytes:   totLog,
				PhysicalBytes:  totPhys,
				ReclaimableEst: 0,
				Meta: map[string]any{
					"prefix": prefix,
					"count":  len(dirs),
				},
			})
		}
	}

	checkParent(artifactRoot)
	for _, e := range entries {
		if e.IsDir() {
			sub := filepath.Join(artifactRoot, e.Name())
			checkParent(sub)
			// Also check 1 more level for nested contraband envs like .indexed-c-work/.pdf-layout-venv
			if subKids, err := os.ReadDir(sub); err == nil {
				for _, sk := range subKids {
					if sk.IsDir() && (sk.Name() == "node_modules" || sk.Name() == ".venv" || strings.HasSuffix(sk.Name(), "-venv")) {
						full := filepath.Join(sub, sk.Name())
						u := fsutil.MeasureDir(full)
						if u.PhysicalBytes >= 50<<20 {
							out = append(out, Finding{
								ID:             "contraband-env:" + full,
								Detector:       "contraband-in-output",
								Category:       "dev_envs",
								Tier:           TierLossless,
								Path:           full,
								Repo:           repoName,
								Summary:        fmt.Sprintf("Throwaway %s installed inside output subfolder (%s)", sk.Name(), fsutil.HumanBytes(u.PhysicalBytes)),
								RecommendedCmd: fmt.Sprintf("Remove throwaway env %q", full),
								LogicalBytes:   u.LogicalBytes,
								PhysicalBytes:  u.PhysicalBytes,
								ReclaimableEst: u.PhysicalBytes,
								AgeDays:        daysSince(u.NewestModTime),
							})
						}
					}
				}
			}
		}
	}
	return out
}

func scanAgentState(cfg config.Config, claimed map[string]bool) []Finding {
	var out []Finding
	home := config.HomeDir()

	// Codex state breakdown
	codexDir := filepath.Join(home, ".codex")
	if st, err := os.Stat(codexDir); err == nil && st.IsDir() {
		claimed[codexDir] = true
		u := fsutil.MeasureDir(codexDir)
		if u.PhysicalBytes >= 500<<20 {
			out = append(out, Finding{
				ID:             "agent-state:codex",
				Detector:       "agent-state",
				Category:       "agent_state",
				Tier:           TierLossless,
				Path:           codexDir,
				Summary:        fmt.Sprintf("Codex state (~/.codex): %s physical (%s logical) — cold sessions/logs compressible transparently via APFS", fsutil.HumanBytes(u.PhysicalBytes), fsutil.HumanBytes(u.LogicalBytes)),
				RecommendedCmd: fmt.Sprintf("spaceguard compress %q --apply", filepath.Join(codexDir, "sessions")),
				LogicalBytes:   u.LogicalBytes,
				PhysicalBytes:  u.PhysicalBytes,
				ReclaimableEst: u.PhysicalBytes / 3,
				AgeDays:        daysSince(u.NewestModTime),
			})
		}
		// Check oversized sqlite DBs directly inside ~/.codex
		if entries, err := os.ReadDir(codexDir); err == nil {
			for _, e := range entries {
				if strings.HasSuffix(e.Name(), ".sqlite") {
					fp := filepath.Join(codexDir, e.Name())
					fs, fi, err := fsutil.StatFile(fp)
					if err == nil && fs.PhysicalBytes >= 500<<20 {
						out = append(out, Finding{
							ID:             "sqlite-bloat:" + fp,
							Detector:       "sqlite-bloat",
							Category:       "agent_state",
							Tier:           TierReview,
							Path:           fp,
							Summary:        fmt.Sprintf("Oversized agent SQLite DB %s (%s)", e.Name(), fsutil.HumanBytes(fs.PhysicalBytes)),
							RecommendedCmd: "Inspect freelist or vacuum when agent is closed",
							LogicalBytes:   fs.LogicalBytes,
							PhysicalBytes:  fs.PhysicalBytes,
							ReclaimableEst: fs.PhysicalBytes / 4,
							AgeDays:        daysSince(fi.ModTime()),
						})
					}
				}
			}
		}
	}

	// Claude state + orphaned project transcript dirs
	claudeProjects := filepath.Join(home, ".claude", "projects")
	if st, err := os.Stat(claudeProjects); err == nil && st.IsDir() {
		claimed[filepath.Join(home, ".claude")] = true
		u := fsutil.MeasureDir(claudeProjects)
		if u.PhysicalBytes >= 200<<20 {
			out = append(out, Finding{
				ID:             "agent-state:claude-projects",
				Detector:       "agent-state",
				Category:       "agent_state",
				Tier:           TierLossless,
				Path:           claudeProjects,
				Summary:        fmt.Sprintf("Claude Code transcripts (~/.claude/projects): %s physical (%s logical) — cold .jsonl files shrink ~8-10x with transparent APFS compression", fsutil.HumanBytes(u.PhysicalBytes), fsutil.HumanBytes(u.LogicalBytes)),
				RecommendedCmd: fmt.Sprintf("spaceguard compress %q --apply", claudeProjects),
				LogicalBytes:   u.LogicalBytes,
				PhysicalBytes:  u.PhysicalBytes,
				ReclaimableEst: int64(float64(u.PhysicalBytes) * 0.7),
				AgeDays:        daysSince(u.NewestModTime),
			})
		}

		// Detect orphaned project folders whose referent worktree/path no longer exists
		if entries, err := os.ReadDir(claudeProjects); err == nil {
			var orphanPhys, orphanLog int64
			var orphanCount int
			for _, e := range entries {
				if !e.IsDir() || !strings.HasPrefix(e.Name(), "-Users-") {
					continue
				}
				// Heuristic decode: `-Users-alice-apps-foo` -> check common worktree prefixes
				if strings.Contains(e.Name(), "--worktrees-") || strings.Contains(e.Name(), "--codex-worktrees-") || strings.Contains(e.Name(), "--claude-worktrees-") {
					// Reconstruct approximate path for dot-folders
					decoded := "/" + strings.TrimPrefix(e.Name(), "-")
					decoded = strings.ReplaceAll(decoded, "--", "/.")
					decoded = strings.ReplaceAll(decoded, "-", "/")
					// Only flag if clearly missing and parent dir exists
					if _, err := os.Stat(decoded); os.IsNotExist(err) {
						ou := fsutil.MeasureDir(filepath.Join(claudeProjects, e.Name()))
						if ou.PhysicalBytes >= 10<<20 {
							orphanPhys += ou.PhysicalBytes
							orphanLog += ou.LogicalBytes
							orphanCount++
						}
					}
				}
			}
			if orphanCount > 0 && orphanPhys >= 50<<20 {
				out = append(out, Finding{
					ID:             "claude-orphan-projects",
					Detector:       "orphaned-transcripts",
					Category:       "agent_state",
					Tier:           TierLossless,
					Path:           claudeProjects,
					Summary:        fmt.Sprintf("%d orphaned Claude transcript folders for deleted worktrees (%s)", orphanCount, fsutil.HumanBytes(orphanPhys)),
					RecommendedCmd: fmt.Sprintf("spaceguard compress %q --apply", claudeProjects),
					LogicalBytes:   orphanLog,
					PhysicalBytes:  orphanPhys,
					ReclaimableEst: int64(float64(orphanPhys) * 0.85),
				})
			}
		}
	}

	// Library/Application Support for Claude, Cursor, Codex
	appSupport := filepath.Join(home, "Library", "Application Support")
	for _, app := range []string{"Claude", "Cursor", "Codex"} {
		p := filepath.Join(appSupport, app)
		if st, err := os.Stat(p); err == nil && st.IsDir() {
			u := fsutil.MeasureDir(p)
			if u.PhysicalBytes >= 500<<20 {
				out = append(out, Finding{
					ID:             "app-support:" + app,
					Detector:       "agent-app-support",
					Category:       "agent_state",
					Tier:           TierInfo,
					Path:           p,
					Summary:        fmt.Sprintf("%s app data in Library/Application Support: %s", app, fsutil.HumanBytes(u.PhysicalBytes)),
					LogicalBytes:   u.LogicalBytes,
					PhysicalBytes:  u.PhysicalBytes,
					ReclaimableEst: 0,
					AgeDays:        daysSince(u.NewestModTime),
				})
			}
		}
	}
	return out
}

func scanSharedStores(claimed map[string]bool) []Finding {
	var out []Finding
	home := config.HomeDir()
	stores := []struct {
		id      string
		label   string
		path    string
		cmd     string
		tier    SafetyTier
		minSize int64
	}{
		{"store:pnpm", "pnpm content-addressable store", filepath.Join(home, "Library", "pnpm"), "pnpm store prune", TierReview, 1 << 30},
		{"store:orbstack", "OrbStack VM / Docker store", filepath.Join(home, "Library", "Group Containers", "HUAQ24HBR6.dev.orbstack"), "docker system df / docker system prune", TierReview, 1 << 30},
		{"store:docker-desktop", "Docker Desktop VM disk", filepath.Join(home, "Library", "Containers", "com.docker.docker", "Data", "vms"), "docker system df / docker system prune", TierReview, 1 << 30},
		{"store:xcode-derived", "Xcode DerivedData", filepath.Join(home, "Library", "Developer", "Xcode", "DerivedData"), "Remove stale Xcode DerivedData folders", TierLossless, 1 << 30},
		{"store:xcode-simulators", "iOS / Xcode Simulators", filepath.Join(home, "Library", "Developer", "CoreSimulator"), "xcrun simctl delete unavailable", TierReview, 2 << 30},
		{"store:homebrew", "Homebrew download cache", filepath.Join(home, "Library", "Caches", "Homebrew"), "brew cleanup", TierLossless, 500 << 20},
		{"store:huggingface", "HuggingFace model cache", filepath.Join(home, ".cache", "huggingface"), "Inspect cached model weights in ~/.cache/huggingface", TierReview, 1 << 30},
		{"store:npm", "npm cache (~/.npm)", filepath.Join(home, ".npm"), "npm cache clean --force", TierLossless, 500 << 20},
		{"store:dotcache", "Developer cache (~/.cache)", filepath.Join(home, ".cache"), "Inspect uv/pip/huggingface caches in ~/.cache", TierReview, 1 << 30},
	}
	for _, s := range stores {
		if st, err := os.Stat(s.path); err == nil && st.IsDir() {
			claimed[s.path] = true
			u := fsutil.MeasureDir(s.path)
			if u.PhysicalBytes >= s.minSize {
				reclaim := int64(0)
				if s.tier == TierLossless {
					reclaim = u.PhysicalBytes
				}
				out = append(out, Finding{
					ID:             s.id,
					Detector:       "shared-store",
					Category:       "caches",
					Tier:           s.tier,
					Path:           s.path,
					Summary:        fmt.Sprintf("%s: %s on disk", s.label, fsutil.HumanBytes(u.PhysicalBytes)),
					RecommendedCmd: s.cmd,
					LogicalBytes:   u.LogicalBytes,
					PhysicalBytes:  u.PhysicalBytes,
					ReclaimableEst: reclaim,
					AgeDays:        daysSince(u.NewestModTime),
				})
			}
		}
	}
	return out
}
