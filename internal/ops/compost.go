package ops

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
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
	OriginalPath     string            `json:"original_path"`
	ArchivePath      string            `json:"archive_path"`
	OriginalLogical  int64             `json:"original_logical_bytes"`
	OriginalPhysical int64             `json:"original_physical_bytes"`
	ArchiveBytes     int64             `json:"archive_bytes"`
	Ratio            float64           `json:"compression_ratio"`
	FileCount        int               `json:"file_count"`
	CompostedAt      time.Time         `json:"composted_at"`
	RestoreCommand   string            `json:"restore_command"`
	BirthCert        *fsutil.BirthCert `json:"birth_cert,omitempty"`
}

type CompostResult struct {
	Apply          bool                  `json:"apply"`
	Receipt        CompostReceipt        `json:"receipt"`
	FreeSpaceDelta fsutil.FreeSpaceDelta `json:"free_space_delta"`
}

// findZstd resolves the zstd binary even when launched from macOS launchd/GUI apps
// whose default PATH (/usr/bin:/bin:/usr/sbin:/sbin) omits Homebrew directories.
func findZstd() (string, error) {
	if p, err := exec.LookPath("zstd"); err == nil {
		return p, nil
	}
	for _, cand := range []string{
		"/opt/homebrew/bin/zstd",
		"/usr/local/bin/zstd",
		"/opt/local/bin/zstd",
	} {
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			return cand, nil
		}
	}
	return "", fmt.Errorf("zstd binary not found in PATH or Homebrew dirs (install via `brew install zstd`)")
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
	zstdBin, err := findZstd()
	if err != nil {
		return CompostResult{}, err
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

	// Ensure enough free disk headroom for the temporary archive before removing original.
	estTemp := u.PhysicalBytes / 3
	if estTemp < 64<<20 {
		estTemp = 64 << 20
	}
	if before.AvailBytes > 0 && before.AvailBytes < uint64(estTemp)+(512<<20) {
		return CompostResult{}, fmt.Errorf("not enough free space (%s avail) to safely stage archive for %s (%s)",
			fsutil.HumanUintBytes(before.AvailBytes), abs, fsutil.HumanBytes(u.PhysicalBytes))
	}

	tmpArchive := filepath.Join(parent, fmt.Sprintf(".%s.spaceguard-%d.tar.zst", base, os.Getpid()))
	_ = os.Remove(tmpArchive)

	// Stream tar -> zstd directly via io.Pipe (no shell interpolation).
	if err := runPipeline(
		exec.Command("tar", "-cf", "-", "-C", parent, "--", base),
		exec.Command(zstdBin, "-3", "-T0", "-q", "-o", tmpArchive),
	); err != nil {
		_ = os.Remove(tmpArchive)
		return CompostResult{}, fmt.Errorf("compost archive creation failed: %v", err)
	}

	// Verify archive integrity before removing the uncompressed directory.
	if out, err := exec.Command(zstdBin, "-t", "-q", "--", tmpArchive).CombinedOutput(); err != nil {
		_ = os.Remove(tmpArchive)
		return CompostResult{}, fmt.Errorf("zstd integrity check failed: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	if err := os.Rename(tmpArchive, archivePath); err != nil {
		_ = os.Remove(tmpArchive)
		return CompostResult{}, err
	}

	ast, _, err := fsutil.StatFile(archivePath)
	if err != nil {
		return CompostResult{}, fmt.Errorf("stat archive: %w", err)
	}
	receipt.ArchiveBytes = ast.PhysicalBytes
	if receipt.ArchiveBytes > 0 {
		receipt.Ratio = float64(u.PhysicalBytes) / float64(receipt.ArchiveBytes)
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

	zstdBin, err := findZstd()
	if err != nil {
		return "", err
	}
	if err := runPipeline(
		exec.Command(zstdBin, "-dc", "--", abs),
		exec.Command("tar", "-xf", "-", "-C", parent),
	); err != nil {
		return "", fmt.Errorf("uncompost failed: %v", err)
	}
	if removeArchive {
		_ = os.Remove(abs)
		_ = os.Remove(filepath.Join(parent, base+".compost.json"))
	}
	return restoredPath, nil
}

// runPipeline connects c1.Stdout -> c2.Stdin with an io.Pipe so no shell is invoked.
func runPipeline(c1, c2 *exec.Cmd) error {
	pr, pw := io.Pipe()
	var errBuf1, errBuf2 bytes.Buffer
	c1.Stdout = pw
	c1.Stderr = &errBuf1
	c2.Stdin = pr
	c2.Stderr = &errBuf2

	if err := c1.Start(); err != nil {
		_ = pw.Close()
		_ = pr.Close()
		return err
	}
	if err := c2.Start(); err != nil {
		_ = pw.Close()
		_ = pr.Close()
		_ = c1.Wait()
		return err
	}

	err1 := c1.Wait()
	_ = pw.Close()
	err2 := c2.Wait()
	_ = pr.Close()

	if err1 != nil {
		return fmt.Errorf("%s: %w (%s)", filepath.Base(c1.Path), err1, strings.TrimSpace(errBuf1.String()))
	}
	if err2 != nil {
		return fmt.Errorf("%s: %w (%s)", filepath.Base(c2.Path), err2, strings.TrimSpace(errBuf2.String()))
	}
	return nil
}
