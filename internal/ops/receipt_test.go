package ops

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/wjayesh/spaceguard/internal/config"
	"github.com/wjayesh/spaceguard/internal/fsutil"
)

func TestCompressedCopiesDeduplicateOnlyOnce(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(t.TempDir(), "source")
	data := bytes.Repeat([]byte("repeated text for APFS compression\n"), 100000)
	if err := os.WriteFile(source, data, 0600); err != nil {
		t.Fatal(err)
	}
	cold := time.Now().Add(-time.Hour)
	for _, name := range []string{"a", "b"} {
		p := filepath.Join(dir, name)
		if out, err := exec.Command("ditto", "--noclone", "--hfsCompression", source, p).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v", out, err)
		}
		if err := os.Chtimes(p, cold, cold); err != nil {
			t.Fatal(err)
		}
		st, _, err := fsutil.StatFile(p)
		if err != nil || !st.Compressed {
			t.Fatalf("expected compressed fixture: %+v %v", st, err)
		}
	}
	opts := DedupeOptions{Paths: []string{dir}, Apply: true}
	first, err := Dedupe(opts)
	if err != nil || first.FilesDeduped != 1 || first.EstimatedSave <= 0 {
		t.Fatalf("independent copies: %+v %v", first, err)
	}
	for _, apply := range []bool{false, true, true} {
		opts.Apply = apply
		r, err := Dedupe(opts)
		if err != nil || r.EstimatedSave != 0 || r.FilesDeduped != 0 || r.AlreadyCloned != 1 {
			t.Fatalf("repeat: %+v %v", r, err)
		}
	}
	for _, name := range []string{"a", "b"} {
		if got, err := os.ReadFile(filepath.Join(dir, name)); err != nil || !bytes.Equal(data, got) {
			t.Fatalf("changed %s: %v", name, err)
		}
	}
}

func TestFileSavingsIndependentOfDiskActivity(t *testing.T) {
	r := NightlyReceipt{Apply: true}
	r.FreeSpaceDelta.DeltaBytes = 2 << 30
	r.FreezeDry.FreeSpaceDelta.DeltaBytes = 1 << 30
	r.Dedupe.EstimatedSave = 630 << 20
	if got := r.fileSavings(); got != 0 {
		t.Fatalf("credited unrelated activity: %d", got)
	}
	r.Compress.SavedPhysBytes = 10
	r.FreezeDry.TotalEstBytes = 20
	r.GitTmpBytes = 30
	r.Composted = []CompostReceipt{{OriginalPhysical: 100, ArchiveBytes: 40}, {OriginalPhysical: 20, ArchiveBytes: 30}}
	r.FreeSpaceDelta.DeltaBytes = -1 << 30
	if got := r.fileSavings(); got != 110 {
		t.Fatalf("net file savings: %d", got)
	}
}

func TestNightlyReceipt(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	cfg := config.Default()
	path := filepath.Join(config.ConfigDir(), "runs.jsonl")
	if _, err := RunNightly(cfg, false, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("dry run wrote a receipt")
	}
	displayed := int64(12345678)
	if _, err := RunNightly(cfg, true, &displayed); err != nil {
		t.Fatal(err)
	}
	if _, err := RunNightly(cfg, true, nil); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	dec := json.NewDecoder(f)
	for _, want := range []struct {
		source   string
		estimate int64
	}{{"menubar", displayed}, {"scan", 0}} {
		var rec NightlyReceipt
		if err := dec.Decode(&rec); err != nil {
			t.Fatal(err)
		}
		if rec.PreRunEstimate == nil || *rec.PreRunEstimate != want.estimate || rec.EstimateSource != want.source ||
			rec.FileSavings == nil || *rec.FileSavings != 0 {
			t.Fatalf("unexpected receipt: %+v", rec)
		}
	}
}
