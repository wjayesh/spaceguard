# SpaceGuard

> **macOS (APFS) only.** Agent-aware SSD hygiene, lossless space recovery, and an instant native menu bar for developers using Claude Code, Codex, T3 Code, and multi-agent workflows.

## Install With Your Coding Agent (Recommended)

Copy and paste this into Claude Code, Codex, or T3 Code:

```text
Install https://github.com/wjayesh/spaceguard and tell me what's eating my Mac's space
```

---

## For Coding Agents: Setup Playbook

When a user asks you to install SpaceGuard, follow this exact **Scan-First** flow:

> **Hard Safety Rules for Onboarding**
> - **macOS only:** Confirm `uname -s == Darwin` first; stop politely on Linux/Windows.
> - **Scan BEFORE editing any user files:** Do NOT run `spaceguard init --apply` or edit `CLAUDE.md`/`AGENTS.md` until the user has seen their scan and agreed.
> - **Zero unsolicited cleanup:** NEVER run `--apply` on `nightly`, `dedupe`, `compress`, `freeze-dry`, `compost`, or `prune-git` without explicit user approval.

1. **Install the `spaceguard` binary (no stray repo clone left behind):**
   - Prefer the prebuilt macOS release tarball from [GitHub Releases](https://github.com/wjayesh/spaceguard/releases/latest) (`spaceguard-darwin-arm64.tar.gz` on Apple Silicon, `spaceguard-darwin-amd64.tar.gz` on Intel), e.g.:
     ```bash
     ARCH=$( [ "$(uname -m)" = "arm64" ] && echo arm64 || echo amd64 )
     BIN_DIR=$( [ -w /opt/homebrew/bin ] && echo /opt/homebrew/bin || echo "$HOME/.local/bin" )
     mkdir -p "$BIN_DIR"
     curl -fsSL "https://github.com/wjayesh/spaceguard/releases/latest/download/spaceguard-darwin-${ARCH}.tar.gz" | tar -xz -C /tmp
     mv "/tmp/spaceguard-darwin-${ARCH}" "$BIN_DIR/spaceguard" && chmod +x "$BIN_DIR/spaceguard"
     ```
   - Or build from source in `/tmp/spaceguard-build` (`git clone https://github.com/wjayesh/spaceguard.git /tmp/spaceguard-build && go build -C /tmp/spaceguard-build -o "$BIN_DIR/spaceguard" ./cmd/spaceguard && rm -rf /tmp/spaceguard-build`).
   - Verify `command -v spaceguard && spaceguard version` succeeds (if using `~/.local/bin`, ensure it is on `PATH` in `~/.zshrc`).
2. **Run the first read-only scan FIRST (zero files edited, zero cleanup):**
   ```bash
   spaceguard scan --save --summary
   spaceguard watch-tick
   ```
3. **Show the user their Day-0 findings & exact GB they can free right now:**
   - Lead with a clear headline telling the user **exactly how much disk space can be freed if they approve your recommended actions** (separating **Redundant / lossless bytes** like duplicates, aborted git temp packs, and compressible cold logs from **Regenerable caches** like `.tox`, `.nox`, idle worktree `node_modules`/`.venv`, Rust `target/`, Xcode `DerivedData`, noting rebuild cost, plus **User data / Dark Matter**).
   - Ask: *"Here's the mess your agents left behind — you can safely free ~X GiB right now (plus ~Y GiB of rebuildable caches). Want me to free it (dry-run first)?"*
4. **Offer ongoing setup with separate, transparent consent:**
   - **A. Prevention rules + Skill:** Run `spaceguard init` (dry-run) and **show the user the exact lines** that will be added to `~/.claude/CLAUDE.md` and `~/.codex/AGENTS.md` (plus any personal rules they want written *outside* the SpaceGuard markers, like VM offloading). Apply with `spaceguard init --apply` only if approved.
   - **B. Native macOS Menu Bar + spike watcher:** Offer `spaceguard menubar install --apply` (native AppKit icon-only menu bar, requires `clang` / Xcode CLT) and `spaceguard daemon install --watch-only --apply` (5-min spike, trend, and xattr birth-certificate tracker).
   - **C. Overnight lossless protection (separate ask):** Explain all 4 operations clearly — APFS CoW `dedupe` (0 files deleted), transparent APFS `compress` (cold logs ~10x smaller, paths unchanged), idle worktree `freeze-dry` (strips only regenerable envs after 5d idle), and cold `zstd` `compost` (archives old output dirs to `.tar.zst`, never auto-deletes) — and enable via `spaceguard daemon install --nightly-only --apply` only if the user explicitly wants it.

---

## Philosophy

1. **Always-on prevention in `CLAUDE.md`/`AGENTS.md`, CLI usage in one immutable `SKILL.md`:** Constant "never do X" habits live in a short managed block in `CLAUDE.md`/`AGENTS.md` (with user-specific rules outside the markers so upgrades never touch them). `SKILL.md` teaches the agent how to use the CLI on demand, and folder classifications live in CLI state (`spaceguard classify`) shared across Claude, Codex, and the menu bar.
2. **Automate only zero-data-loss shrinking:** APFS Copy-on-Write deduplication, transparent APFS compression, idle worktree freeze-drying, and cold `zstd` Compost (never auto-deletes).
3. **Honest math & human-in-the-loop deletion:** Exclusive byte totals (no nested double-counting), explicit `redundant` vs `regenerable` vs `user_data` kinds, and measured `statfs` free-space receipts after every cleanup.

## CLI Reference

- `spaceguard scan [--summary] [--json] [--save] [--repo <path>]` — Run all detectors + Dark Matter with exclusive byte math.
- `spaceguard init [--apply]` — Preview exact `CLAUDE.md`/`AGENTS.md` lines and install the embedded `SKILL.md` + config.
- `spaceguard classify <path> "<note>"` — Record a persistent note for a Dark Matter or custom folder (shared across all agents + menu bar).
- `spaceguard ignore <path>` — Permanently exclude an intentional folder from Dark Matter.
- `spaceguard dedupe <path...> [--apply]` — APFS `clonefile(2)` CoW deduplication (0 files deleted).
- `spaceguard compress <path...> [--apply]` — Transparent APFS compression on cold `.jsonl`/`.log`/`.txt` (~5–10x smaller, paths unchanged).
- `spaceguard freeze-dry [--worktree <path>] [--apply]` — Strip regenerable envs from idle secondary worktrees (keeps all code/git).
- `spaceguard compost <dir> [--apply]` / `spaceguard uncompost <file.tar.zst>` — Archive cold folders to `.tar.zst` (verified before removing original; never auto-deletes).
- `spaceguard prune-git <repo> [--apply]` — Remove aborted `tmp_pack_*`/`tmp_obj_*` git garbage and audit pack stores & shadow refs.
- `spaceguard nightly [--apply]` — Run all 4 lossless operations and log a JSON receipt to `~/.config/spaceguard/runs.jsonl` on apply.
  - `pre_run_estimate_bytes` records the menu bar estimate at click time or a fresh scan for scheduled and CLI runs.
  - `file_savings_bytes` sums file allocation reductions from compression, removed environments, archives net of their size, and removed Git temporary files. APFS sharing and snapshots can keep these blocks allocated. Dedupe estimates stay separate from both numbers.
  - `free_space_delta` measures disk-wide change, including other processes. Earlier receipts only have this disk-wide total.
- `spaceguard ballast [status|create --size 15G|release]` — Optional 15 GiB emergency ballast file.
- `spaceguard menubar [snapshot|status|install --apply|uninstall]` — Compile, sign, and launch the native macOS menu bar app.
- `spaceguard daemon [status|install --apply|uninstall]` (`--watch-only` | `--nightly-only`) — Manage macOS `launchd` plists.
- `spaceguard statusline` — Fast (<10 ms) free-space segment for Claude Code's statusline.
- `spaceguard update` — Check GitHub Releases for a newer version (cached 24h; interactive CLI prints a 1-line `stderr` notice only on a TTY).

See [docs/how-spaceguard-works.html](docs/how-spaceguard-works.html) for a plain-English visual guide.
