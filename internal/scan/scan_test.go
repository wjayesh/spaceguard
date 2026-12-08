package scan

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestDetectLoopsAndContrabandNoDuplicates(t *testing.T) {
	tmp := t.TempDir()
	// Create output/task-a/node_modules with > 50 MiB
	nm := filepath.Join(tmp, "task-a", "node_modules")
	if err := os.MkdirAll(nm, 0o755); err != nil {
		t.Fatal(err)
	}
	// Write 52 MiB of non-zero data so APFS allocates physical blocks
	chunk := bytes.Repeat([]byte("a"), 1<<20)
	f, err := os.Create(filepath.Join(nm, "bundle.js"))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 52; i++ {
		if _, err := f.Write(chunk); err != nil {
			f.Close()
			t.Fatal(err)
		}
	}
	f.Close()

	findings := detectLoopsAndContraband(tmp, "demo")
	matches := 0
	for _, fd := range findings {
		if fd.Path == nm {
			matches++
			if fd.Tier != TierReview {
				t.Fatalf("expected contraband-in-output to be TierReview (not auto-deleted by lossless pass), got %s", fd.Tier)
			}
			if fd.Kind != KindRegenerable {
				t.Fatalf("expected contraband-in-output to have KindRegenerable, got %s", fd.Kind)
			}
		}
	}
	if matches != 1 {
		t.Fatalf("expected exactly 1 contraband finding for %s, got %d", nm, matches)
	}
}

func TestMeasureCompressibleSkipsAlreadyCompressed(t *testing.T) {
	tmp := t.TempDir()
	p := filepath.Join(tmp, "transcript.jsonl")
	payload := bytes.Repeat([]byte(`{"role":"assistant","content":"spaceguard-test-compressible-line"}`+"\n"), 10000)
	if err := os.WriteFile(p, payload, 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-10 * 24 * time.Hour)
	_ = os.Chtimes(p, old, old)

	beforeBytes, beforeCnt := measureCompressible(tmp, 7)
	if beforeCnt != 1 || beforeBytes <= 0 {
		t.Fatalf("expected 1 uncompressed cold file, got cnt=%d bytes=%d", beforeCnt, beforeBytes)
	}

	// Compress via ditto --noclone --hfsCompression (same mechanism as ops.Compress)
	compressed := p + ".cmp"
	if out, err := exec.Command("ditto", "--noclone", "--hfsCompression", p, compressed).CombinedOutput(); err != nil {
		t.Fatalf("ditto failed: %v (%s)", err, string(out))
	}
	_ = os.Chtimes(compressed, old, old)
	if err := os.Rename(compressed, p); err != nil {
		t.Fatal(err)
	}

	afterBytes, afterCnt := measureCompressible(tmp, 7)
	if afterCnt != 0 || afterBytes != 0 {
		t.Fatalf("expected 0 compressible bytes after APFS compression, got cnt=%d bytes=%d", afterCnt, afterBytes)
	}
}
