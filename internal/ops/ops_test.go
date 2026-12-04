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
