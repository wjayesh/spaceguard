package menubar

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wjayesh/spaceguard/internal/config"
)

func TestReceiptLabels(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if err := os.MkdirAll(config.ConfigDir(), 0700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ line, headline, subtitle string }{
		{`{"free_space_delta":{"measured_freed_bytes":-1048576}}`, "Disk-wide change: -1.0 MiB", "File savings unavailable"},
		{`{"file_savings_bytes":0,"pre_run_estimate_bytes":0,"free_space_delta":{"measured_freed_bytes":2147483648}}`, "File savings: 0 B (excl. dedupe)", "Est. ~0 B · Disk-wide +2.0 GiB"},
	} {
		if err := os.WriteFile(filepath.Join(config.ConfigDir(), "runs.jsonl"), []byte(tc.line+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		got := readLastReceipt()
		if got == nil || got.Headline != tc.headline || !strings.Contains(got.Subtitle, tc.subtitle) {
			t.Fatalf("unexpected receipt: %+v", got)
		}
	}
}
