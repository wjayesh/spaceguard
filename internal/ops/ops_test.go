package ops

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/wjayesh/spaceguard/internal/fsutil"
)

func TestAPFSDedupeAndCompostRoundtrip(t *testing.T) {
	tmp := t.TempDir()

	// Create two identical 2 MiB cold files to verify real APFS clonefile dedupe
	payload := bytes.Repeat([]byte("spaceguard-test-payload-0123456789abcdef"), 60000) // ~2.4 MB
	f1 := filepath.Join(tmp, "a.json")
	f2 := filepath.Join(tmp, "b.json")
	if err := os.WriteFile(f1, payload, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f2, payload, 0o644); err != nil {
		t.Fatal(err)
	}
	oldTime := time.Now().Add(-2 * time.Hour)
	_ = os.Chtimes(f1, oldTime, oldTime)
	_ = os.Chtimes(f2, oldTime, oldTime)

	// Dry-run first
	dry, err := Dedupe(DedupeOptions{Paths: []string{tmp}, MinBytes: 1 << 20, ColdMins: 10, Apply: false})
	if err != nil {
		t.Fatalf("dedupe dry-run failed: %v", err)
	}
	if dry.DuplicateGroups != 1 || dry.FilesDeduped != 1 {
		t.Fatalf("expected 1 dup group & 1 deduped file, got %+v", dry)
	}

	// Real APFS clonefile apply
	live, err := Dedupe(DedupeOptions{Paths: []string{tmp}, MinBytes: 1 << 20, ColdMins: 10, Apply: true})
	if err != nil {
		t.Fatalf("dedupe apply failed: %v", err)
	}
	if live.FilesDeduped != 1 || live.Errors != 0 {
		t.Fatalf("unexpected live dedupe result: %+v", live)
	}

	// Second dedupe pass MUST recognize that f1 and f2 already share APFS extents (idempotent!)
	second, err := Dedupe(DedupeOptions{Paths: []string{tmp}, MinBytes: 1 << 20, ColdMins: 10, Apply: false})
	if err != nil {
		t.Fatalf("second dedupe dry-run failed: %v", err)
	}
	if second.FilesDeduped != 0 || second.EstimatedSave != 0 || second.AlreadyCloned != 1 {
		t.Fatalf("expected second pass to detect already-cloned APFS extents (0 deduped, 0 est, 1 already_cloned), got %+v", second)
	}

	// Verify mutating f2 does NOT mutate f1 (Copy-on-Write independence!)
	if err := os.WriteFile(f2, []byte("mutated-independently"), 0o644); err != nil {
		t.Fatal(err)
	}
	b1, _ := os.ReadFile(f1)
	if !bytes.Equal(b1, payload) {
		t.Fatalf("CoW safety failed: mutating cloned file affected original!")
	}

	// Test transparent APFS compression on cold JSONL
	coldLog := filepath.Join(tmp, "cold.jsonl")
	if err := os.WriteFile(coldLog, payload, 0o644); err != nil {
		t.Fatal(err)
	}
	veryOld := time.Now().Add(-10 * 24 * time.Hour)
	_ = os.Chtimes(coldLog, veryOld, veryOld)

	cres, err := Compress(CompressOptions{Paths: []string{tmp}, ColdDays: 7, MinBytes: 256 << 10, Apply: true})
	if err != nil {
		t.Fatalf("compress failed: %v", err)
	}
	if cres.CompressedFiles != 1 || cres.SavedPhysBytes <= 0 {
		t.Fatalf("expected transparent APFS compression savings, got %+v", cres)
	}
	st, _, err := fsutil.StatFile(coldLog)
	if err != nil || !st.Compressed {
		t.Fatalf("expected UF_COMPRESSED flag on %s, got %+v err=%v", coldLog, st, err)
	}
	// Verify file reads back identically!
	gotLog, err := os.ReadFile(coldLog)
	if err != nil || !bytes.Equal(gotLog, payload) {
		t.Fatalf("compressed file did not read back identically")
	}

	// Test zstd Compost + Uncompost roundtrip
	sub := filepath.Join(tmp, "old-repair-run")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "trace.json"), payload, 0o644); err != nil {
		t.Fatal(err)
	}
	compRes, err := Compost(sub, true)
	if err != nil {
		t.Fatalf("compost failed: %v", err)
	}
	if _, err := os.Stat(sub); !os.IsNotExist(err) {
		t.Fatalf("expected original dir to be removed after verified compost")
	}
	if _, err := os.Stat(compRes.Receipt.ArchivePath); err != nil {
		t.Fatalf("expected archive at %s: %v", compRes.Receipt.ArchivePath, err)
	}
	restored, err := Uncompost(compRes.Receipt.ArchivePath, true)
	if err != nil {
		t.Fatalf("uncompost failed: %v", err)
	}
	gotTrace, err := os.ReadFile(filepath.Join(restored, "trace.json"))
	if err != nil || !bytes.Equal(gotTrace, payload) {
		t.Fatalf("uncomposted file did not match original")
	}
}

func TestFreezeDrySkipsSymlinkedNodeModules(t *testing.T) {
	tmp := t.TempDir()
	realNM := filepath.Join(tmp, "main-node-modules")
	if err := os.MkdirAll(realNM, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(realNM, "pkg.js"), bytes.Repeat([]byte("a"), 65536), 0o644); err != nil {
		t.Fatal(err)
	}
	wt := filepath.Join(tmp, "wt-1")
	if err := os.MkdirAll(wt, 0o755); err != nil {
		t.Fatal(err)
	}
	// Secondary worktrees have a .git FILE
	if err := os.WriteFile(filepath.Join(wt, ".git"), []byte("gitdir: /tmp/fake\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realNM, filepath.Join(wt, "node_modules")); err != nil {
		t.Fatal(err)
	}
	if got := existingEnvDirs(wt); len(got) != 0 {
		t.Fatalf("expected symlinked node_modules to be ignored, got %v", got)
	}
	if got := sumEnvBytes(wt); got != 0 {
		t.Fatalf("expected 0 bytes for symlinked node_modules, got %d", got)
	}
}

func TestFindZstdFallbackWithoutHomebrewInPATH(t *testing.T) {
	t.Setenv("PATH", "/usr/bin:/bin:/usr/sbin:/sbin")
	bin, err := findZstd()
	if err != nil {
		t.Skipf("zstd not installed on this machine: %v", err)
	}
	if bin == "" {
		t.Fatalf("expected non-empty zstd path")
	}
}

func TestDedupeInteriorEditedCloneNotOverwrittenAndPreservesMode(t *testing.T) {
	tmp := t.TempDir()
	// Create a 2 MiB original, an APFS clone edited in its interior (same size, same start/end extents!),
	// and a separate independent copy of the original with different permissions (0600 vs 0644).
	payload := bytes.Repeat([]byte("A"), 2<<20)
	orig := filepath.Join(tmp, "orig.bin")
	editedClone := filepath.Join(tmp, "edited-clone.bin")
	separate := filepath.Join(tmp, "separate.bin")

	if err := os.WriteFile(orig, payload, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := fsutil.CloneFile(orig, editedClone); err != nil {
		t.Fatal(err)
	}
	// Mutate only the middle 4 KiB of editedClone (start and end extents stay shared with orig!)
	f, err := os.OpenFile(editedClone, os.O_RDWR, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteAt([]byte("INTERIOR-EDIT-MUST-SURVIVE"), 1<<20); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()

	if err := os.WriteFile(separate, payload, 0o600); err != nil {
		t.Fatal(err)
	}

	old := time.Now().Add(-2 * time.Hour)
	for _, p := range []string{orig, editedClone, separate} {
		_ = os.Chtimes(p, old, old)
	}

	res, err := Dedupe(DedupeOptions{Paths: []string{tmp}, MinBytes: 1 << 20, ColdMins: 10, Apply: true})
	if err != nil {
		t.Fatalf("dedupe failed: %v", err)
	}
	if res.FilesDeduped != 1 || res.Errors != 0 {
		t.Fatalf("expected exactly 1 file deduped (orig/separate), got %+v", res)
	}

	// Verify interior edit on editedClone survived untouched!
	gotEdited, err := os.ReadFile(editedClone)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(gotEdited, []byte("INTERIOR-EDIT-MUST-SURVIVE")) {
		t.Fatalf("data loss: interior-edited APFS clone was overwritten by dedupe!")
	}

	// Verify permissions on separate (0600) and orig (0644) were both preserved!
	stSep, err := os.Stat(separate)
	if err != nil {
		t.Fatal(err)
	}
	if stSep.Mode().Perm() != 0o600 {
		t.Fatalf("expected separate.bin mode 0600 preserved, got %o", stSep.Mode().Perm())
	}
	stOrig, err := os.Stat(orig)
	if err != nil {
		t.Fatal(err)
	}
	if stOrig.Mode().Perm() != 0o644 {
		t.Fatalf("expected orig.bin mode 0644 preserved, got %o", stOrig.Mode().Perm())
	}
}

func TestCompostNoShellInjection(t *testing.T) {
	tmp := t.TempDir()
	marker := filepath.Join(tmp, "pwned")
	evilDir := filepath.Join(tmp, "-$(touch "+marker+")")
	if err := os.MkdirAll(evilDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(evilDir, "data.txt"), []byte("safe-content"), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := Compost(evilDir, true)
	if err != nil {
		t.Fatalf("compost of special-named dir failed: %v", err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatalf("shell injection occurred: marker file %s was created!", marker)
	}
	restored, err := Uncompost(res.Receipt.ArchivePath, true)
	if err != nil {
		t.Fatalf("uncompost of special-named archive failed: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(restored, "data.txt"))
	if err != nil || string(got) != "safe-content" {
		t.Fatalf("restored content mismatch: %q err=%v", string(got), err)
	}
}
