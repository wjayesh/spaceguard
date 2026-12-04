package scan

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/wjayesh/spaceguard/internal/config"
)

func LastScanPath() string {
	return filepath.Join(config.StateDir(), "last_scan.json")
}

func SaveReport(report ScanReport) error {
	if err := os.MkdirAll(config.StateDir(), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp := LastScanPath() + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, LastScanPath())
}

func LoadReport() (ScanReport, bool, error) {
	b, err := os.ReadFile(LastScanPath())
	if err != nil {
		if os.IsNotExist(err) {
			return ScanReport{}, false, nil
		}
		return ScanReport{}, false, err
	}
	var report ScanReport
	if err := json.Unmarshal(b, &report); err != nil {
		return ScanReport{}, false, err
	}
	return report, true, nil
}
