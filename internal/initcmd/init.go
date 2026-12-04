package initcmd

import (
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/wjayesh/spaceguard/internal/config"
)

//go:embed SKILL.md
var embeddedSkill string

const (
	markerStart = "<!-- spaceguard:start -->"
	markerEnd   = "<!-- spaceguard:end -->"
)

// Crisp, short always-on prevention rules (managed inside markers).
// Any user-specific personal rules (e.g. VM offloading) belong OUTSIDE these markers so upgrades never overwrite them.
const globalRulesBlock = `<!-- spaceguard:start -->
## Storage Hygiene (SpaceGuard)
- **No unignored repo artifacts:** Write large outputs/scratch to ` + "`~/.agent-scratch/<task>/`" + ` or a verified gitignored dir (` + "`git check-ignore -q`" + `) — agent checkpoints pack unignored files into ` + "`.git`" + `.
- **Bounded loops:** Polling/heartbeat scripts must overwrite ` + "`latest/`" + ` atomically + append compact deltas, or keep a ring buffer (last 3–5 ticks max).
- **APFS clones & clean staging:** On macOS, copy large datasets with ` + "`cp -c`" + ` / ` + "`cp -cR`" + ` (0-byte CoW clone); delete intermediate repair/staging dirs after verifying deliverables; don't keep raw + verified archive doubles.
- **Code-only worktrees & clean teardown:** Never nest worktrees inside a repo or copy artifacts into secondary worktrees; tear down via ` + "`git worktree remove`" + ` + ` + "`git worktree prune`" + `.
- **No contraband envs:** Never install ` + "`node_modules`" + ` or ` + "`.venv`" + ` inside ` + "`output/`" + ` dirs; reuse ` + "`uv`" + `/` + "`tox-uv`" + `/` + "`pnpm`" + ` shared stores; clean aborted ` + "`tmp_pack_*`" + ` git temp files.
- **Disk triage:** When asked about disk space or cleanup, invoke the ` + "`spaceguard`" + ` skill and CLI (` + "`spaceguard scan --save --summary`" + `).
<!-- spaceguard:end -->`

func GlobalRulesPreview() string {
	return globalRulesBlock
}

type InitAction struct {
	Target  string `json:"target"`
	Status  string `json:"status"`
	Details string `json:"details"`
}

type InitResult struct {
	Apply        bool         `json:"apply"`
	RulesPreview string       `json:"rules_preview"`
	Actions      []InitAction `json:"actions"`
}

func Run(apply bool) (InitResult, error) {
	home := config.HomeDir()
	res := InitResult{
		Apply:        apply,
		RulesPreview: globalRulesBlock,
	}

	cfgPath := config.ConfigPath()
	if _, err := os.Stat(cfgPath); os.IsNotExist(err) {
		if apply {
			if err := config.Save(config.Default()); err != nil {
				return res, err
			}
			res.Actions = append(res.Actions, InitAction{Target: cfgPath, Status: "created", Details: "default config written"})
		} else {
			res.Actions = append(res.Actions, InitAction{Target: cfgPath, Status: "would_create", Details: "default config"})
		}
	} else {
		res.Actions = append(res.Actions, InitAction{Target: cfgPath, Status: "exists", Details: "kept existing config"})
	}

	scratchDir := config.Default().ScratchDir
	if _, err := os.Stat(scratchDir); os.IsNotExist(err) {
		if apply {
			_ = os.MkdirAll(scratchDir, 0o755)
			res.Actions = append(res.Actions, InitAction{Target: scratchDir, Status: "created", Details: "canonical out-of-repo scratch root"})
		} else {
			res.Actions = append(res.Actions, InitAction{Target: scratchDir, Status: "would_create", Details: "canonical out-of-repo scratch root"})
		}
	}

	// Immutable SKILL.md (single source of truth via //go:embed) installed to detected agents
	skillTargets := []struct {
		root string
		dest string
	}{
		{filepath.Join(home, ".claude"), filepath.Join(home, ".claude", "skills", "spaceguard", "SKILL.md")},
		{filepath.Join(home, ".codex"), filepath.Join(home, ".codex", "skills", "spaceguard", "SKILL.md")},
	}
	for _, st := range skillTargets {
		if _, err := os.Stat(st.root); err != nil {
			continue
		}
		if apply {
			if err := os.MkdirAll(filepath.Dir(st.dest), 0o755); err != nil {
				return res, err
			}
			if err := atomicWriteFile(st.dest, []byte(embeddedSkill), 0o644); err != nil {
				return res, err
			}
			res.Actions = append(res.Actions, InitAction{Target: st.dest, Status: "installed", Details: "spaceguard skill (embedded single source)"})
		} else {
			res.Actions = append(res.Actions, InitAction{Target: st.dest, Status: "would_install", Details: "spaceguard skill (embedded single source)"})
		}
	}

	// Compact always-on prevention rules in ~/.claude/CLAUDE.md and ~/.codex/AGENTS.md (balanced-marker atomic write)
	ruleTargets := []struct {
		root string
		file string
	}{
		{filepath.Join(home, ".claude"), filepath.Join(home, ".claude", "CLAUDE.md")},
		{filepath.Join(home, ".codex"), filepath.Join(home, ".codex", "AGENTS.md")},
	}
	for _, rt := range ruleTargets {
		if _, err := os.Stat(rt.root); err != nil {
			continue
		}
		status, err := syncRuleBlock(rt.file, apply)
		if err != nil {
			return res, err
		}
		res.Actions = append(res.Actions, InitAction{Target: rt.file, Status: status, Details: "compact always-on storage rules (marker-scoped)"})
	}

	return res, nil
}

// syncRuleBlock validates balanced markers strictly so malformed manual edits can never swallow user content,
// and writes atomically via temp file + rename.
func syncRuleBlock(path string, apply bool) (string, error) {
	existing := ""
	if b, err := os.ReadFile(path); err == nil {
		existing = string(b)
	}

	startCount := strings.Count(existing, markerStart)
	endCount := strings.Count(existing, markerEnd)
	if startCount != endCount || startCount > 1 {
		return "", fmt.Errorf("unbalanced SpaceGuard markers in %s (found %d start, %d end); fix manually before syncing", path, startCount, endCount)
	}

	var updated string
	status := "updated"
	if startCount == 1 {
		s := strings.Index(existing, markerStart)
		e := strings.Index(existing, markerEnd)
		if e < s {
			return "", fmt.Errorf("inverted SpaceGuard markers in %s; fix manually before syncing", path)
		}
		endIdx := e + len(markerEnd)
		updated = existing[:s] + globalRulesBlock + existing[endIdx:]
		if updated == existing {
			return "up_to_date", nil
		}
	} else {
		if strings.TrimSpace(existing) == "" {
			updated = globalRulesBlock + "\n"
		} else {
			updated = strings.TrimRight(existing, "\n") + "\n\n" + globalRulesBlock + "\n"
		}
		status = "appended"
	}

	if !apply {
		return "would_" + status, nil
	}
	if err := atomicWriteFile(path, []byte(updated), 0o644); err != nil {
		return "", err
	}
	return status, nil
}

func atomicWriteFile(path string, data []byte, perm os.FileMode) error {
	tmp := fmt.Sprintf("%s.spaceguard-%d.tmp", path, os.Getpid())
	if err := os.WriteFile(tmp, data, perm); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
