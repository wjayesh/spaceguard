package fsutil

import (
	"fmt"
	"math"
	"strings"
)

func HumanBytes(b int64) string {
	sign := ""
	if b < 0 {
		sign = "-"
		b = -b
	}
	return sign + HumanUintBytes(uint64(b))
}

func HumanUintBytes(b uint64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := uint64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	units := []string{"KiB", "MiB", "GiB", "TiB", "PiB"}
	if exp >= len(units) {
		exp = len(units) - 1
	}
	val := float64(b) / float64(div)
	if val >= 100 {
		return fmt.Sprintf("%.0f %s", math.Round(val), units[exp])
	}
	return fmt.Sprintf("%.1f %s", val, units[exp])
}

func ParseSize(s string) (int64, error) {
	s = strings.TrimSpace(strings.ToUpper(s))
	if s == "" {
		return 0, fmt.Errorf("empty size")
	}
	mult := int64(1)
	switch {
	case strings.HasSuffix(s, "GIB") || strings.HasSuffix(s, "GB") || strings.HasSuffix(s, "G"):
		mult = 1 << 30
		s = strings.TrimRight(s, "GIB")
	case strings.HasSuffix(s, "MIB") || strings.HasSuffix(s, "MB") || strings.HasSuffix(s, "M"):
		mult = 1 << 20
		s = strings.TrimRight(s, "MIB")
	case strings.HasSuffix(s, "KIB") || strings.HasSuffix(s, "KB") || strings.HasSuffix(s, "K"):
		mult = 1 << 10
		s = strings.TrimRight(s, "KIB")
	case strings.HasSuffix(s, "B"):
		s = strings.TrimSuffix(s, "B")
	}
	var val float64
	if _, err := fmt.Sscanf(strings.TrimSpace(s), "%f", &val); err != nil {
		return 0, fmt.Errorf("invalid size %q: %w", s, err)
	}
	if val < 0 {
		return 0, fmt.Errorf("size cannot be negative")
	}
	return int64(val * float64(mult)), nil
}

type FreeSpaceDelta struct {
	BeforeAvail uint64 `json:"before_avail_bytes"`
	AfterAvail  uint64 `json:"after_avail_bytes"`
	DeltaBytes  int64  `json:"measured_freed_bytes"`
}

func MeasureDelta(before, after DiskStats) FreeSpaceDelta {
	return FreeSpaceDelta{
		BeforeAvail: before.AvailBytes,
		AfterAvail:  after.AvailBytes,
		DeltaBytes:  int64(after.AvailBytes) - int64(before.AvailBytes),
	}
}
