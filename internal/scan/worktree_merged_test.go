package scan

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=SpaceGuard Test",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=SpaceGuard Test",
		"GIT_COMMITTER_EMAIL=test@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s failed: %v\n%s", args, dir, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func TestScanGitReposMergedWorktreeDetection(t *testing.T) {
	base := t.TempDir()
	// Resolve symlinks (macOS /var -> /private/var) so git worktree list paths match filepath.Join.
	if resolved, err := filepath.EvalSymlinks(base); err == nil {
		base = resolved
	}
	repo := filepath.Join(base, "demo-repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}

	runGit(t, repo, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "add", "README.md")
	runGit(t, repo, "commit", "-m", "initial commit")

	// 1. Regular merge (--no-ff): clean merged worktree -> should be flagged as worktree-merged (KindRedundant).
	wtMergedClean := filepath.Join(base, "wt-merged-clean")
	runGit(t, repo, "worktree", "add", "-b", "feat/merged-clean", wtMergedClean, "main")
	if err := os.WriteFile(filepath.Join(wtMergedClean, "a.txt"), []byte("feature a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, wtMergedClean, "add", "a.txt")
	runGit(t, wtMergedClean, "commit", "-m", "add feature a")
	runGit(t, repo, "merge", "--no-ff", "feat/merged-clean", "-m", "merge feat/merged-clean")

	// 2. Single-commit squash / cherry-pick merge (different SHA, same patch-id) -> detected via git cherry.
	wtSquashed := filepath.Join(base, "wt-squashed")
	runGit(t, repo, "worktree", "add", "-b", "feat/squashed", wtSquashed, "main")
	if err := os.WriteFile(filepath.Join(wtSquashed, "b.txt"), []byte("feature b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, wtSquashed, "add", "b.txt")
	runGit(t, wtSquashed, "commit", "-m", "add feature b")
	runGit(t, repo, "cherry-pick", "feat/squashed")

	// 3. Merged branch WITH dirty uncommitted file -> flagged as worktree-merged (KindUserData, warns to review dirty files).
	wtMergedDirty := filepath.Join(base, "wt-merged-dirty")
	runGit(t, repo, "worktree", "add", "-b", "feat/merged-dirty", wtMergedDirty, "main")
	if err := os.WriteFile(filepath.Join(wtMergedDirty, "c.txt"), []byte("feature c\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, wtMergedDirty, "add", "c.txt")
	runGit(t, wtMergedDirty, "commit", "-m", "add feature c")
	runGit(t, repo, "merge", "--no-ff", "feat/merged-dirty", "-m", "merge feat/merged-dirty")
	if err := os.WriteFile(filepath.Join(wtMergedDirty, "wip-untracked.txt"), []byte("unsaved work\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 4. Unmerged WIP worktree -> must NOT be marked merged.
	wtWIP := filepath.Join(base, "wt-wip")
	runGit(t, repo, "worktree", "add", "-b", "feat/wip", wtWIP, "main")
	if err := os.WriteFile(filepath.Join(wtWIP, "wip.txt"), []byte("in progress\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, wtWIP, "add", "wip.txt")
	runGit(t, wtWIP, "commit", "-m", "wip commit")

	// 5. Brand-new worktree just branched off main (0 commits ahead, IdleDays=0) -> must NOT be falsely marked merged.
	wtFresh := filepath.Join(base, "wt-fresh")
	runGit(t, repo, "worktree", "add", "-b", "feat/fresh", wtFresh, "main")

	// 6. Detached HEAD worktree -> must NOT be marked merged.
	wtDetached := filepath.Join(base, "wt-detached")
	runGit(t, repo, "worktree", "add", "--detach", wtDetached, "main")

	_, wts, findings := ScanGitRepos([]string{repo}, 5)

	wtByPath := map[string]WorktreeInfo{}
	for _, wt := range wts {
		wtByPath[filepath.Clean(wt.Path)] = wt
	}
	findingByPath := map[string]Finding{}
	for _, f := range findings {
		if f.Detector == "worktree-merged" {
			findingByPath[filepath.Clean(f.Path)] = f
		}
	}

	// Check 1: regular merge clean
	if wt := wtByPath[wtMergedClean]; !wt.Merged || wt.MergedInto != "main" || wt.DirtyFiles != 0 {
		t.Fatalf("expected wt-merged-clean to be merged into main and clean, got %+v", wt)
	}
	if f, ok := findingByPath[wtMergedClean]; !ok || f.Tier != TierReview || f.Kind != KindRedundant || !strings.Contains(f.RecommendedCmd, "worktree remove") {
		t.Fatalf("unexpected finding for wt-merged-clean: ok=%v finding=%+v", ok, f)
	}

	// Check 2: cherry-pick / squash merge
	if wt := wtByPath[wtSquashed]; !wt.Merged || wt.MergedInto != "main" {
		t.Fatalf("expected wt-squashed to be detected as merged via git cherry, got %+v", wt)
	}
	if _, ok := findingByPath[wtSquashed]; !ok {
		t.Fatalf("expected worktree-merged finding for wt-squashed")
	}

	// Check 3: merged + dirty
	if wt := wtByPath[wtMergedDirty]; !wt.Merged || wt.DirtyFiles != 1 {
		t.Fatalf("expected wt-merged-dirty to be merged with 1 dirty file, got %+v", wt)
	}
	if f, ok := findingByPath[wtMergedDirty]; !ok || f.Tier != TierReview || f.Kind != KindUserData || !strings.Contains(f.RecommendedCmd, "Review dirty files") {
		t.Fatalf("unexpected finding for wt-merged-dirty: ok=%v finding=%+v", ok, f)
	}

	// Check 4: unmerged WIP
	if wt := wtByPath[wtWIP]; wt.Merged {
		t.Fatalf("expected wt-wip NOT to be marked merged, got %+v", wt)
	}
	if _, ok := findingByPath[wtWIP]; ok {
		t.Fatalf("unexpected worktree-merged finding for wt-wip")
	}

	// Check 5: fresh 0-commit branch off main
	if wt := wtByPath[wtFresh]; wt.Merged {
		t.Fatalf("expected fresh 0-commit branch wt-fresh NOT to be marked merged, got %+v", wt)
	}
	if _, ok := findingByPath[wtFresh]; ok {
		t.Fatalf("unexpected worktree-merged finding for wt-fresh")
	}

	// Check 6: detached HEAD
	if wt := wtByPath[wtDetached]; wt.Merged || !wt.Detached {
		t.Fatalf("expected wt-detached to be detached and NOT merged, got %+v", wt)
	}
	if _, ok := findingByPath[wtDetached]; ok {
		t.Fatalf("unexpected worktree-merged finding for wt-detached")
	}
}
