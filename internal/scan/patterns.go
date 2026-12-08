package scan

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/wjayesh/spaceguard/internal/config"
	"github.com/wjayesh/spaceguard/internal/fsutil"
)

var compressibleLogExts = map[string]bool{
	".jsonl": true, ".json": true, ".log": true, ".txt": true,
	".csv": true, ".tsv": true, ".ndjson": true, ".md": true, ".xml": true,
}

var timestampSuffixRe = regexp.MustCompile(`^([a-zA-Z0-9_.-]+?)[-_](20\d{6}(?:T\d{6}Z)?|\d{4}-\d{2}-\d{2}|\d{8,}|v\d+|retry\d+)$`)

// ScanBehaviorPatterns detects heartbeats, contraband envs in output dirs, cold artifact/repair dirs,
// multiplied dev envs, agent state bloat, SQLite DBs, and orphaned Claude project dirs.
func ScanBehaviorPatterns(cfg config.Config, mainRepos []string) ([]Finding, map[string]bool) {
	var (
		mu       sync.Mutex
		findings []Finding
		claimed  = map[string]bool{}
		wg       sync.WaitGroup
	)

	// 1. Scan inside each main repo concurrently.
	sem := make(chan struct{}, 6)
	for _, repo := range mainRepos {
		wg.Add(1)
		go func(repo string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			repoName := filepath.Base(repo)
			localClaimed := []string{repo}
			var localFindings []Finding

			// Check top-level suspect artifact dirs
			for _, sub := range SuspectOutputDirs {
				p := filepath.Join(repo, sub)
				st, err := os.Lstat(p)
				if err != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
					continue
				}
				localClaimed = append(localClaimed, p)
				u := fsutil.MeasureDir(p)
				if u.PhysicalBytes < 100<<20 {
					continue
				}
				age := daysSince(u.NewestModTime)
				tier := TierReview
				rec := fmt.Sprintf("spaceguard dedupe %q && spaceguard compost %q", p, p)
				reclaim := int64(0)
				if age >= cfg.CompostColdDays {
					tier = TierLossless
					rec = fmt.Sprintf("spaceguard compost %q --apply", p)
					reclaim = int64(float64(u.PhysicalBytes) * 0.75)
				}
				localFindings = append(localFindings, Finding{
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
					ReclaimableEst: reclaim,
					AgeDays:        age,
					BirthCert:      fsutil.ReadBirthCert(p),
				})

				// Look 1-2 levels deep for heartbeat/timestamped sibling loops AND contraband node_modules/.venv!
				localFindings = append(localFindings, detectLoopsAndContraband(p, repoName)...)
			}

			// Check heavy test/build caches (.tox, .nox, .mypy_cache, Rust target/) directly inside repo.
			// These are regenerable (safe to delete with confirmation), NOT deleted by the lossless nightly pass.
			for _, cacheDir := range []string{".tox", ".nox", ".mypy_cache", "target"} {
				cp := filepath.Join(repo, cacheDir)
				// Only treat target/ as a Rust build dir if Cargo.toml exists beside it
				if cacheDir == "target" {
					if _, err := os.Stat(filepath.Join(repo, "Cargo.toml")); err != nil {
						continue
					}
				}
				if st, err := os.Lstat(cp); err == nil && st.IsDir() && st.Mode()&os.ModeSymlink == 0 {
					localClaimed = append(localClaimed, cp)
					u := fsutil.MeasureDir(cp)
					if u.PhysicalBytes >= 200<<20 {
						age := daysSince(u.NewestModTime)
						rec := fmt.Sprintf("Remove %q (regenerates on next test/typecheck)", cp)
						if cacheDir == "target" {
							rec = fmt.Sprintf("cargo clean --manifest-path %q", filepath.Join(repo, "Cargo.toml"))
						}
						localFindings = append(localFindings, Finding{
							ID:             "dev-cache:" + cp,
							Detector:       "dev-env-cache",
							Category:       "dev_envs",
							Tier:           TierReview,
							Kind:           KindRegenerable,
							Path:           cp,
							Repo:           repoName,
							Summary:        fmt.Sprintf("Regenerable %s cache (%s, %dd untouched)", cacheDir, fsutil.HumanBytes(u.PhysicalBytes), age),
							RecommendedCmd: rec,
							LogicalBytes:   u.LogicalBytes,
							PhysicalBytes:  u.PhysicalBytes,
							ReclaimableEst: 0,
							AgeDays:        age,
						})
					}
				}
			}

			mu.Lock()
			for _, c := range localClaimed {
				claimed[c] = true
			}
			findings = append(findings, localFindings...)
			mu.Unlock()
		}(repo)
	}

	// 2. Scan Agent State roots and shared dev stores concurrently with repo scans.
	var (
		agentFindings []Finding
		agentClaimed  = map[string]bool{}
		storeFindings []Finding
		storeClaimed  = map[string]bool{}
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		agentFindings = scanAgentState(cfg, agentClaimed)
	}()
	go func() {
		defer wg.Done()
		storeFindings = scanSharedStores(storeClaimed)
	}()

	wg.Wait()
	for k, v := range agentClaimed {
		claimed[k] = v
	}
	for k, v := range storeClaimed {
		claimed[k] = v
	}
	findings = append(findings, agentFindings...)
	findings = append(findings, storeFindings...)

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
			// Regenerable but requires explicit removal (not auto-deleted by lossless pass).
			if name == "node_modules" || name == ".venv" || strings.HasSuffix(name, "-venv") {
				u := fsutil.MeasureDir(full)
				if u.PhysicalBytes >= 50<<20 {
					out = append(out, Finding{
						ID:             "contraband-env:" + full,
						Detector:       "contraband-in-output",
						Category:       "dev_envs",
						Tier:           TierReview,
						Kind:           KindRegenerable,
						Path:           full,
						Repo:           repoName,
						Summary:        fmt.Sprintf("Throwaway %s installed inside output dir (%s, %dd old)", name, fsutil.HumanBytes(u.PhysicalBytes), daysSince(u.NewestModTime)),
						RecommendedCmd: fmt.Sprintf("Remove throwaway env %q", full),
						LogicalBytes:   u.LogicalBytes,
						PhysicalBytes:  u.PhysicalBytes,
						ReclaimableEst: 0,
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
		}
	}
	return out
}

// measureCompressible counts physical bytes of cold, uncompressed text/JSONL files matching ops.Compress criteria.
func measureCompressible(root string, coldDays int) (uncompPhys int64, fileCount int) {
	if coldDays <= 0 {
		coldDays = 7
	}
	cutoff := time.Now().Add(-time.Duration(coldDays) * 24 * time.Hour)
	const minBytes int64 = 256 << 10
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if d.Name() == ".git" || d.Name() == "node_modules" || d.Name() == ".venv" {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(d.Name()))
		if !compressibleLogExts[ext] {
			return nil
		}
		fst, fi, err := fsutil.StatFile(p)
		if err != nil || !fi.Mode().IsRegular() {
			return nil
		}
		if fst.Compressed || fst.LogicalBytes < minBytes || fst.Nlink > 1 || fi.ModTime().After(cutoff) {
			return nil
		}
		uncompPhys += fst.PhysicalBytes
		fileCount++
		return nil
	})
	return uncompPhys, fileCount
}

func scanAgentState(cfg config.Config, claimed map[string]bool) []Finding {
	var out []Finding
	home := config.HomeDir()

	// Codex state breakdown
	codexDir := filepath.Join(home, ".codex")
	if st, err := os.Stat(codexDir); err == nil && st.IsDir() {
		claimed[codexDir] = true
		codexSessions := filepath.Join(codexDir, "sessions")
		if sst, err := os.Stat(codexSessions); err == nil && sst.IsDir() {
			uncompPhys, cnt := measureCompressible(codexSessions, cfg.CompressColdDays)
			estSave := int64(float64(uncompPhys) * 0.75)
			if estSave >= 50<<20 {
				u := fsutil.MeasureDir(codexSessions)
				out = append(out, Finding{
					ID:             "agent-state:codex-sessions",
					Detector:       "agent-state",
					Category:       "agent_state",
					Tier:           TierLossless,
					Path:           codexSessions,
					Summary:        fmt.Sprintf("Codex sessions (~/.codex/sessions): %d cold uncompressed logs (%s, ~%s reclaimable via APFS compress)", cnt, fsutil.HumanBytes(uncompPhys), fsutil.HumanBytes(estSave)),
					RecommendedCmd: fmt.Sprintf("spaceguard compress %q --apply", codexSessions),
					LogicalBytes:   u.LogicalBytes,
					PhysicalBytes:  u.PhysicalBytes,
					ReclaimableEst: estSave,
					AgeDays:        daysSince(u.NewestModTime),
				})
			}
		}
		// Check oversized sqlite DBs directly inside ~/.codex
		if entries, err := os.ReadDir(codexDir); err == nil {
			for _, e := range entries {
				if strings.HasSuffix(e.Name(), ".sqlite") {
					fp := filepath.Join(codexDir, e.Name())
					fst, fi, err := fsutil.StatFile(fp)
					if err == nil && fst.PhysicalBytes >= 500<<20 {
						out = append(out, Finding{
							ID:             "sqlite-bloat:" + fp,
							Detector:       "sqlite-bloat",
							Category:       "agent_state",
							Tier:           TierReview,
							Path:           fp,
							Summary:        fmt.Sprintf("Oversized agent SQLite DB %s (%s)", e.Name(), fsutil.HumanBytes(fst.PhysicalBytes)),
							RecommendedCmd: "Inspect freelist or vacuum when agent is closed",
							LogicalBytes:   fst.LogicalBytes,
							PhysicalBytes:  fst.PhysicalBytes,
							ReclaimableEst: 0,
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
		uncompPhys, cnt := measureCompressible(claudeProjects, cfg.CompressColdDays)
		estSave := int64(float64(uncompPhys) * 0.75)
		if estSave >= 50<<20 {
			u := fsutil.MeasureDir(claudeProjects)
			out = append(out, Finding{
				ID:             "agent-state:claude-projects",
				Detector:       "agent-state",
				Category:       "agent_state",
				Tier:           TierLossless,
				Path:           claudeProjects,
				Summary:        fmt.Sprintf("Claude Code transcripts (~/.claude/projects): %d cold uncompressed logs (%s, ~%s reclaimable via APFS compress)", cnt, fsutil.HumanBytes(uncompPhys), fsutil.HumanBytes(estSave)),
				RecommendedCmd: fmt.Sprintf("spaceguard compress %q --apply", claudeProjects),
				LogicalBytes:   u.LogicalBytes,
				PhysicalBytes:  u.PhysicalBytes,
				ReclaimableEst: estSave,
				AgeDays:        daysSince(u.NewestModTime),
			})
		}

		// Detect orphaned project folders whose referent worktree/path no longer exists
		if entries, err := os.ReadDir(claudeProjects); err == nil {
			var orphanPhys, orphanLog, orphanUncomp int64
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
					// Only flag if clearly missing
					if _, err := os.Stat(decoded); os.IsNotExist(err) {
						orphanDir := filepath.Join(claudeProjects, e.Name())
						ou := fsutil.MeasureDir(orphanDir)
						if ou.PhysicalBytes >= 10<<20 {
							orphanPhys += ou.PhysicalBytes
							orphanLog += ou.LogicalBytes
							uPhys, _ := measureCompressible(orphanDir, cfg.CompressColdDays)
							orphanUncomp += uPhys
							orphanCount++
						}
					}
				}
			}
			if orphanCount > 0 && orphanPhys >= 50<<20 {
				tier := TierReview
				rec := "Inspect or remove orphaned Claude transcript folders for deleted worktrees"
				reclaim := int64(0)
				if orphanUncomp >= 50<<20 {
					tier = TierLossless
					rec = fmt.Sprintf("spaceguard compress %q --apply", claudeProjects)
					reclaim = int64(float64(orphanUncomp) * 0.75)
				}
				out = append(out, Finding{
					ID:             "claude-orphan-projects",
					Detector:       "orphaned-transcripts",
					Category:       "agent_state",
					Tier:           tier,
					Path:           claudeProjects,
					Summary:        fmt.Sprintf("%d orphaned Claude transcript folders for deleted worktrees (%s)", orphanCount, fsutil.HumanBytes(orphanPhys)),
					RecommendedCmd: rec,
					LogicalBytes:   orphanLog,
					PhysicalBytes:  orphanPhys,
					ReclaimableEst: reclaim,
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
	home := config.HomeDir()
	stores := []struct {
		id           string
		label        string
		path         string
		cmd          string
		tier         SafetyTier
		minSize      int64
		tccProtected bool
	}{
		{"store:pnpm", "pnpm content-addressable store", filepath.Join(home, "Library", "pnpm"), "pnpm store prune", TierReview, 1 << 30, false},
		{"store:orbstack", "OrbStack VM / Docker store", filepath.Join(home, "Library", "Group Containers", "HUAQ24HBR6.dev.orbstack"), "docker system df / docker system prune", TierReview, 1 << 30, true},
		{"store:docker-desktop", "Docker Desktop VM disk", filepath.Join(home, "Library", "Containers", "com.docker.docker", "Data", "vms"), "docker system df / docker system prune", TierReview, 1 << 30, true},
		{"store:xcode-derived", "Xcode DerivedData", filepath.Join(home, "Library", "Developer", "Xcode", "DerivedData"), "Remove stale Xcode DerivedData folders", TierReview, 1 << 30, false},
		{"store:xcode-simulators", "iOS / Xcode Simulators", filepath.Join(home, "Library", "Developer", "CoreSimulator"), "xcrun simctl delete unavailable", TierReview, 2 << 30, false},
		{"store:homebrew", "Homebrew download cache", filepath.Join(home, "Library", "Caches", "Homebrew"), "brew cleanup", TierReview, 500 << 20, false},
		{"store:huggingface", "HuggingFace model cache", filepath.Join(home, ".cache", "huggingface"), "Inspect cached model weights in ~/.cache/huggingface", TierReview, 1 << 30, false},
		{"store:npm", "npm cache (~/.npm)", filepath.Join(home, ".npm"), "npm cache clean --force", TierReview, 500 << 20, false},
		{"store:dotcache", "Developer cache (~/.cache)", filepath.Join(home, ".cache"), "Inspect uv/pip/huggingface caches in ~/.cache", TierReview, 1 << 30, false},
	}

	var (
		mu  sync.Mutex
		out []Finding
		wg  sync.WaitGroup
	)
	for _, s := range stores {
		s := s
		wg.Add(1)
		go func() {
			defer wg.Done()
			st, err := os.Lstat(s.path)
			if err != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
				return
			}
			mu.Lock()
			claimed[s.path] = true
			mu.Unlock()

			var u fsutil.DirUsage
			if s.tccProtected {
				// Bound App Container walks so a macOS TCC consent modal or stalled OrbStack/Docker
				// virtual mount can never hang `spaceguard scan`.
				var ok bool
				u, ok = fsutil.MeasureDirWithTimeout(s.path, 3*time.Second)
				if !ok {
					return
				}
			} else {
				u = fsutil.MeasureDir(s.path)
			}
			if u.PhysicalBytes >= s.minSize {
				mu.Lock()
				out = append(out, Finding{
					ID:             s.id,
					Detector:       "shared-store",
					Category:       "caches",
					Tier:           s.tier,
					Kind:           KindRegenerable,
					Path:           s.path,
					Summary:        fmt.Sprintf("%s: %s on disk", s.label, fsutil.HumanBytes(u.PhysicalBytes)),
					RecommendedCmd: s.cmd,
					LogicalBytes:   u.LogicalBytes,
					PhysicalBytes:  u.PhysicalBytes,
					ReclaimableEst: 0,
					AgeDays:        daysSince(u.NewestModTime),
				})
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	return out
}
