---
name: spaceguard
description: Diagnose, shrink, or safely clean macOS coding-agent SSD bloat using the spaceguard CLI and classify Dark Matter folders. Invoke when the user asks what is taking up disk space, wants to reclaim space safely, or pastes a SpaceGuard audit/item prompt.
---

# SpaceGuard — CLI Usage & Disk Triage Skill

> This skill is immutable and managed by SpaceGuard. Persistent folder notes live in CLI storage (`spaceguard classify <path> "<note>"`, surfaced automatically in `spaceguard scan --summary`). Always-on passive prevention rules live in `CLAUDE.md` / `AGENTS.md`.

## Workflow When Asked About Disk Space

1. **Run the fast deterministic summary scan first:**
   ```bash
   spaceguard scan --save --summary
   ```
   Use `spaceguard scan --json --save` only if you need the full item list. Do not improvise slow ad-hoc `du`/`find` loops.

2. **Lead with ONE simple, unmistakable headline + 3 plain-English buckets (never a confusing tier × kind matrix):**
   - **Headline:** State clearly: *"You have **X GiB free**. You can **safely free ~A GiB right now** without losing your data. Beyond that, **B GiB** sits in items that need your decision (actual savings depend on what you prune — dry-run will confirm), and **C GiB** is in N unclassified folders (Dark Matter — just size on disk until you tell me what to keep)."*
   - **Bucket 1 — Safe to free right now (~A GiB, zero user data lost):** transparent compression of cold logs/transcripts, cold gitignored folder `compost` (`.tar.zst`, never auto-deleted), idle worktree `freeze-dry`, APFS `dedupe`, and aborted git temp files.
   - **Bucket 2 — Needs your call (B GiB on disk, savings confirmed via dry-run):** regenerable caches (`.tox`/`.nox`/`.mypy_cache`/Rust `target/`/Homebrew/npm/Xcode `DerivedData`/throwaway envs in `output/`), big `.git` pack stores, unignored `output/` folders, repeating `heartbeat-*` loops, `pnpm`/OrbStack/Docker stores, heavy or already-merged worktrees (`worktree-merged`, removable via `git -C <repo> worktree remove <path>` after approval), and local APFS / Time Machine snapshots (`apfs-snapshots`, which can keep blocks from deleted worktrees pinned until thinned via `tmutil thinlocalsnapshots`). Never add their raw disk size to "safely freeable" unless a dry-run verified it.
   - **Bucket 3 — Unclassified / Dark Matter (C GiB on disk):** unknown large folders outside standard rules; explain what's inside and ask whether to `compost`, `delete`, `classify`, or `ignore`.

3. **Execute ONLY approved actions via SpaceGuard CLI primitives (dry-run first):**
   - `spaceguard dedupe <path> [--apply]` — APFS `clonefile(2)` CoW dedupe (0 files deleted).
   - `spaceguard compress <path> [--apply]` — transparent APFS compression on cold `.jsonl`/`.log`/`.txt` (~5–10x smaller, paths unchanged).
   - `spaceguard freeze-dry [--worktree <path>] [--apply]` — strips only regenerable envs on idle secondary worktrees (keeps 100% of code/git).
   - `spaceguard compost <dir> [--apply]` / `spaceguard uncompost <file.tar.zst>` — packs cold folder to `.tar.zst` (verified before removing original; never auto-deletes).
   - `spaceguard prune-git <repo> [--apply]` — cleans aborted `tmp_pack_*`/`tmp_obj_*` git garbage and audits oversized pack stores & shadow checkpoint refs.
   - If a runaway script/watcher caused the bloat (e.g. a heartbeat loop), offer to fix the producing script at the source so it does not recur.

4. **Record Dark Matter classifications in the CLI (shared across Claude, Codex, and Menu Bar):**
   - `spaceguard classify <path> "<short note>"` (appears in future scans and menu bar), and/or
   - `spaceguard ignore <path>` if it is intentional and should stop appearing in Dark Matter.
   - Put any new personal always-on rule (e.g. VM offloading) **outside** the `<!-- spaceguard:start -->` / `<!-- spaceguard:end -->` markers in `CLAUDE.md` / `AGENTS.md`.

5. **Report file savings and disk changes separately.** Compare `pre_run_estimate_bytes` with `file_savings_bytes` when available. Both exclude dedupe. Report dedupe estimates separately. The disk-wide `free_space_delta` includes unrelated activity and can be negative.
