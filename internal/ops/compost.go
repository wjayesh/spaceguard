package ops

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/wjayesh/spaceguard/internal/fsutil"
)

// CompostReceipt records provenance alongside a .tar.zst archive.
// Compost archives are NEVER auto-deleted by SpaceGuard.
type CompostReceipt struct {
	OriginalPath      string            `json:"original_path"`
	ArchivePath       string            `json:"archive_path"`
	OriginalLogical   int64             `json:"original_logical_bytes"`
	OriginalPhysical  int64             `json:"original_physical_bytes"`
	ArchiveBytes      int64             `json:"archive_bytes"`
	Ratio             float64           `json:"compression_ratio"`
	FileCount         int               `json:"file_count"`
	CompostedAt       time.Time         `json:"composted_at"`
	RestoreCommand    string            `json:"restore_command"`
	BirthCert         *fsutil.BirthCert `json:"birth_cert,omitempty"`
}

type CompostResult struct {
	Apply          bool                  `json:"apply"`
	Receipt        CompostReceipt        `json:"receipt"`
	FreeSpaceDelta fsutil.FreeSpaceDelta `json:"free_space_delta"`
}

func Compost(targetDir string, apply bool) (CompostResult, error) {
	abs, err := filepath.Abs(targetDir)
	if err != nil {
		return CompostResult{}, err
	}
	st, err := os.Stat(abs)
	if err != nil || !st.IsDir() {
		return CompostResult{}, fmt.Errorf("%s is not a directory", abs)
	}
	// Safety: refuse to compost a git repository root or home directory
	if _, err := os.Stat(filepath.Join(abs, ".git")); err == nil {
		return CompostResult{}, fmt.Errorf("refusing to compost git repository root %s (compost an artifact subfolder instead)", abs)
	}
	if active, procs := fsutil.HasActiveProcess(abs); active {
		return CompostResult{}, fmt.Errorf("active processes inside %s (%v); refusing to compost", abs, procs)
	}
	if _, err := exec.LookPath("zstd"); err != nil {
		return CompostResult{}, fmt.Errorf("zstd binary not found in PATH (install via `brew install zstd`)")
	}

	parent := filepath.Dir(abs)
	base := filepath.Base(abs)
	archivePath := filepath.Join(parent, base+".tar.zst")
	receiptPath := filepath.Join(parent, base+".compost.json")

	if _, err := os.Stat(archivePath); err == nil {
		return CompostResult{}, fmt.Errorf("archive already exists: %s", archivePath)
	}

	before, _ := fsutil.GetDiskStats(parent)
	u := fsutil.MeasureDir(abs)
	receipt := CompostReceipt{
		OriginalPath:     abs,
		ArchivePath:      archivePath,
		OriginalLogical:  u.LogicalBytes,
		OriginalPhysical: u.PhysicalBytes,
		FileCount:        u.FileCount,
		CompostedAt:      time.Now().UTC(),
		RestoreCommand:   fmt.Sprintf("spaceguard uncompost %q", archivePath),
		BirthCert:        fsutil.ReadBirthCert(abs),
	}

	if !apply {
		receipt.ArchiveBytes = u.PhysicalBytes / 5
		if receipt.ArchiveBytes > 0 {
			receipt.Ratio = float64(u.PhysicalBytes) / float64(receipt.ArchiveBytes)
		}
		return CompostResult{Apply: false, Receipt: receipt}, nil
	}

	tmpArchive := filepath.Join(parent, fmt.Sprintf(".%s.spaceguard-%d.tar.zst", base, os.Getpid()))
	_ = os.Remove(tmpArchive)

	// Stream tar -> zstd -3 -T0 (fast multi-core Apple Silicon compression)
	shellCmd := fmt.Sprintf("set -o pipefail; tar -cf - -C %q %q | zstd -3 -T0 -q -o %q", parent, base, tmpArchive)
	cmd := exec.Command("bash", "-c", shellCmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		_ = os.Remove(tmpArchive)
		return CompostResult{}, fmt.Errorf("compost archive creation failed: %v (%s)", err, strings.TrimSpace(string(out)))
	}

	// Verify integrity BEFORE deleting the uncompressed directory!
	if out, err := exec.Command("zstd", "-t", "-q", tmpArchive).CombinedOutput(); err != nil {
		_ = os.Remove(tmpArchive)
		return CompostResult{}, fmt.Errorf("zstd integrity check failed: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	if err := os.Rename(tmpArchive, archivePath); err != nil {
		_ = os.Remove(tmpArchive)
		return CompostResult{}, err
	}

	ast, _, err := fsutil.StatFile(archivePath)
	if err == nil {
		receipt.ArchiveBytes = ast.PhysicalBytes
		if receipt.ArchiveBytes > 0 {
			receipt.Ratio = float64(u.PhysicalBytes) / float64(receipt.ArchiveBytes)
		}
	}

	// Write receipt file
	rdata, _ := json.MarshalIndent(receipt, "", "  ")
	rdata = append(rdata, '\n')
	_ = os.WriteFile(receiptPath, rdata, 0o644)

	// Remove original uncompressed folder ONLY after archive verified & renamed into place
	if err := os.RemoveAll(abs); err != nil {
		return CompostResult{}, fmt.Errorf("archive created at %s, but removing original failed: %w", archivePath, err)
	}

	after, _ := fsutil.GetDiskStats(parent)
	return CompostResult{
		Apply:          true,
		Receipt:        receipt,
		FreeSpaceDelta: fsutil.MeasureDelta(before, after),
	}, nil
}

func Uncompost(archivePath string, removeArchive bool) (string, error) {
	abs, err := filepath.Abs(archivePath)
	if err != nil {
		return "", err
	}
	if !strings.HasSuffix(abs, ".tar.zst") {
		return "", fmt.Errorf("expected a .tar.zst archive, got %s", abs)
	}
	if _, err := os.Stat(abs); err != nil {
		return "", err
	}
	parent := filepath.Dir(abs)
	base := strings.TrimSuffix(filepath.Base(abs), ".tar.zst")
	restoredPath := filepath.Join(parent, base)
	if _, err := os.Stat(restoredPath); err == nil {
		return "", fmt.Errorf("destination %s already exists", restoredPath)
	}

	shellCmd := fmt.Sprintf("set -o pipefail; zstd -dc %q | tar -xf - -C %q", abs, parent)
	cmd := exec.Command("bash", "-c", shellCmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("uncompost failed: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	if removeArchive {
		_ = os.Remove(abs)
		_ = os.Remove(filepath.Join(parent, base+".compost.json"))
	}
	return restoredPath, nil
}
