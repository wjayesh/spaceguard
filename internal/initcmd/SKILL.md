---
name: spaceguard
description: Diagnose, shrink, or safely clean macOS coding-agent SSD bloat using the spaceguard CLI and classify Dark Matter folders. Invoke when the user asks what is taking up disk space, wants to reclaim space safely, or pastes a SpaceGuard audit/item prompt.
---

# SpaceGuard — CLI Usage & Disk Triage Skill

> This skill is immutable and managed by SpaceGuard. Persistent machine-specific folder classifications live in CLI storage (`spaceguard classify <path> "<note>"`, surfaced automatically in `spaceguard scan --summary`). Always-on passive prevention rules live in `CLAUDE.md` / `AGENTS.md`.

## Workflow When Asked About Disk Space

1. **Run the fast deterministic summary scan first:**
   ```bash
   spaceguard scan --save --summary
   ```
   Use `spaceguard scan --json --save` only if you need the full item list. Do not improvise slow ad-hoc `du`/`find` loops when `spaceguard` already computes exclusive bytes, separates `redundant` vs `regenerable` vs `user_data`, and lists `dark_matter`.

2. **Present a crisp breakdown grouped honestly by kind:**
   - **Redundant / lossless (0 files deleted):** aborted `tmp_pack_*` git garbage, APFS CoW dedupe, transparent APFS compression on cold logs/transcripts, repeating heartbeat loops.
   - **Regenerable caches & idle envs:** idle worktree `node_modules`/`.venv` (`freeze-dry`), `.tox`/`.nox`/Rust `target/`, Xcode `DerivedData`, Homebrew/pnpm/OrbStack stores (note rebuild/redownload cost).
   - **User data & Dark Matter:** repo `output/`/`.artifacts/`, oversized SQLite DBs, and unclassified large folders in `dark_matter` (explain what created them and offer `compost` or `ignore`).

3. **Execute ONLY approved actions via SpaceGuard CLI primitives (dry-run first):**
   - `spaceguard dedupe <path> [--apply]` — APFS `clonefile(2)` CoW dedupe (0 files deleted).
   - `spaceguard compress <path> [--apply]` — transparent APFS compression on cold `.jsonl`/`.log`/`.txt` (~5–10x smaller, paths unchanged).
   - `spaceguard freeze-dry [--worktree <path>] [--apply]` — strips only regenerable envs on idle secondary worktrees (keeps 100% of code/git).
   - `spaceguard compost <dir> [--apply]` / `spaceguard uncompost <file.tar.zst>` — packs cold folder to `.tar.zst` (verified before removing original; never auto-deletes).
   - `spaceguard prune-git <repo> [--apply]` — cleans aborted `tmp_pack_*`/`tmp_obj_*` git garbage and audits oversized pack stores & shadow checkpoint refs.
   - If a runaway script/watcher caused the bloat (e.g. a heartbeat loop), offer to fix the producing script at the source so it does not recur.

4. **Record Dark Matter classifications in the CLI (shared across Claude, Codex, and Menu Bar):**
   - When the user classifies an unclassified folder, run:
     - `spaceguard classify <path> "<short note>"` (appears in future scans and menu bar), and/or
     - `spaceguard ignore <path>` if it is intentional and should stop appearing in Dark Matter.
   - If the user wants a new always-on prevention habit (e.g. VM offloading), append it **outside** the `<!-- spaceguard:start -->` / `<!-- spaceguard:end -->` markers in `CLAUDE.md` / `AGENTS.md` so SpaceGuard upgrades never touch it.

5. **Always report actual measured freed space:** Show the `free_space_delta` returned by the CLI (`statfs` before/after) rather than trusting logical folder sizes alone.
