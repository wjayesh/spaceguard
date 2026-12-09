package scan

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/wjayesh/spaceguard/internal/fsutil"
)

var tmSnapshotDateRe = regexp.MustCompile(`(\d{4}-\d{2}-\d{2}-\d{6})`)

// ScanAPFSSnapshots inspects local APFS snapshots on the macOS Data volume
// (e.g. Time Machine local snapshots or third-party backup snapshots) that can
// keep blocks from deleted worktrees/files pinned on disk until thinned or expired.
func ScanAPFSSnapshots(purgeableBytes uint64) ([]APFSSnapshotInfo, []Finding) {
	mount := detectAPFSDataMount()
	return scanAPFSSnapshotsAtMount(mount, purgeableBytes, time.Now())
}

func detectAPFSDataMount() string {
	if st, err := os.Stat("/System/Volumes/Data"); err == nil && st.IsDir() {
		return "/System/Volumes/Data"
	}
	return "/"
}

func scanAPFSSnapshotsAtMount(mount string, purgeableBytes uint64, now time.Time) ([]APFSSnapshotInfo, []Finding) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var snaps []APFSSnapshotInfo
	seen := map[string]bool{}

	if out, err := exec.CommandContext(ctx, "diskutil", "apfs", "listSnapshots", "-plist", mount).Output(); err == nil && len(out) > 0 {
		if parsed, perr := parseDiskutilSnapshotsPlist(out, mount, now); perr == nil {
			for _, s := range parsed {
				if !seen[s.Name] {
					seen[s.Name] = true
					snaps = append(snaps, s)
				}
			}
		}
	}

	// Cross-check with tmutil in case diskutil returned nothing or missed a Time Machine snapshot.
	if out, err := exec.CommandContext(ctx, "tmutil", "listlocalsnapshots", mount).Output(); err == nil && len(out) > 0 {
		for _, s := range parseTmutilSnapshots(string(out), mount, now) {
			if !seen[s.Name] {
				seen[s.Name] = true
				snaps = append(snaps, s)
			}
		}
	}

	snaps = filterActionableSnapshots(snaps)
	sort.Slice(snaps, func(i, j int) bool {
		if snaps[i].AgeHours != snaps[j].AgeHours {
			return snaps[i].AgeHours > snaps[j].AgeHours
		}
		return snaps[i].Name < snaps[j].Name
	})

	findings := buildSnapshotFindings(snaps, mount, purgeableBytes)
	return snaps, findings
}

func filterActionableSnapshots(snaps []APFSSnapshotInfo) []APFSSnapshotInfo {
	var out []APFSSnapshotInfo
	for _, s := range snaps {
		if s.Name == "" {
			continue
		}
		// macOS Signed System Volume always mounts a non-purgeable com.apple.os.update-*
		// snapshot on /. Never flag the sealed boot snapshot as user-actionable bloat.
		if s.Source == "os_update" && !s.Purgeable && s.Mount == "/" {
			continue
		}
		out = append(out, s)
	}
	return out
}

func classifySnapshotSource(name string) string {
	switch {
	case strings.HasPrefix(name, "com.apple.TimeMachine."):
		return "time_machine"
	case strings.HasPrefix(name, "com.apple.os.update-"):
		return "os_update"
	default:
		return "apfs"
	}
}

func enrichSnapshotTime(s *APFSSnapshotInfo, now time.Time) {
	m := tmSnapshotDateRe.FindStringSubmatch(s.Name)
	if len(m) < 2 {
		return
	}
	t, err := time.ParseInLocation("2006-01-02-150405", m[1], now.Location())
	if err != nil {
		return
	}
	s.CreatedAt = t.Format(time.RFC3339)
	h := int(now.Sub(t).Hours())
	if h < 0 {
		h = 0
	}
	s.AgeHours = h
}

func parseDiskutilSnapshotsPlist(data []byte, mount string, now time.Time) ([]APFSSnapshotInfo, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	var (
		snaps           []APFSSnapshotInfo
		inSnapshotsArr  bool
		topKey          string
		depth           int
		snapshotsArrDep int
	)

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			switch t.Name.Local {
			case "key":
				if !inSnapshotsArr {
					var k string
					if err := dec.DecodeElement(&k, &t); err != nil {
						return nil, err
					}
					depth--
					topKey = k
				}
			case "array":
				if topKey == "Snapshots" && !inSnapshotsArr {
					inSnapshotsArr = true
					snapshotsArrDep = depth
					topKey = ""
				}
			case "dict":
				if inSnapshotsArr && depth == snapshotsArrDep+1 {
					s, err := decodeSnapshotDict(dec, mount, now)
					if err != nil {
						return nil, err
					}
					depth--
					if s.Name != "" {
						snaps = append(snaps, s)
					}
				}
			}
		case xml.EndElement:
			if inSnapshotsArr && t.Name.Local == "array" && depth == snapshotsArrDep {
				inSnapshotsArr = false
			}
			depth--
		}
	}
	return snaps, nil
}

func decodeSnapshotDict(dec *xml.Decoder, mount string, now time.Time) (APFSSnapshotInfo, error) {
	s := APFSSnapshotInfo{Mount: mount}
	var curKey string
	for {
		tok, err := dec.Token()
		if err != nil {
			return s, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "key":
				var k string
				if err := dec.DecodeElement(&k, &t); err != nil {
					return s, err
				}
				curKey = k
			case "string":
				var v string
				if err := dec.DecodeElement(&v, &t); err != nil {
					return s, err
				}
				switch curKey {
				case "SnapshotName":
					s.Name = strings.TrimSpace(v)
				case "SnapshotUUID":
					s.UUID = strings.TrimSpace(v)
				}
				curKey = ""
			case "integer":
				var v string
				if err := dec.DecodeElement(&v, &t); err != nil {
					return s, err
				}
				if curKey == "SnapshotXID" {
					if n, perr := strconv.ParseInt(strings.TrimSpace(v), 10, 64); perr == nil {
						s.XID = n
					}
				}
				curKey = ""
			case "true":
				if err := dec.Skip(); err != nil {
					return s, err
				}
				if curKey == "Purgeable" {
					s.Purgeable = true
				}
				curKey = ""
			case "false":
				if err := dec.Skip(); err != nil {
					return s, err
				}
				if curKey == "Purgeable" {
					s.Purgeable = false
				}
				curKey = ""
			default:
				if err := dec.Skip(); err != nil {
					return s, err
				}
				curKey = ""
			}
		case xml.EndElement:
			if t.Name.Local == "dict" {
				s.Source = classifySnapshotSource(s.Name)
				enrichSnapshotTime(&s, now)
				return s, nil
			}
		}
	}
}

func parseTmutilSnapshots(output, mount string, now time.Time) []APFSSnapshotInfo {
	var out []APFSSnapshotInfo
	for _, raw := range strings.Split(output, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasSuffix(line, ":") || strings.ContainsAny(line, " \t") {
			continue
		}
		s := APFSSnapshotInfo{
			Name:      line,
			Mount:     mount,
			Source:    classifySnapshotSource(line),
			Purgeable: strings.HasPrefix(line, "com.apple.TimeMachine."),
		}
		enrichSnapshotTime(&s, now)
		out = append(out, s)
	}
	return out
}

func buildSnapshotFindings(snaps []APFSSnapshotInfo, mount string, purgeableBytes uint64) []Finding {
	if len(snaps) == 0 {
		return nil
	}

	var (
		tmCount        int
		purgeableCount int
		oldestHours    int
		hasAge         bool
		sampleNames    []string
	)
	for _, s := range snaps {
		if s.Source == "time_machine" {
			tmCount++
		}
		if s.Purgeable {
			purgeableCount++
		}
		if s.CreatedAt != "" {
			if !hasAge || s.AgeHours > oldestHours {
				oldestHours = s.AgeHours
				hasAge = true
			}
		}
		if len(sampleNames) < 10 {
			sampleNames = append(sampleNames, s.Name)
		}
	}

	var details []string
	if tmCount > 0 {
		details = append(details, fmt.Sprintf("%d Time Machine", tmCount))
	}
	otherCount := len(snaps) - tmCount
	if otherCount > 0 {
		details = append(details, fmt.Sprintf("%d other APFS", otherCount))
	}
	if hasAge {
		details = append(details, "oldest "+formatSnapshotAge(oldestHours))
	}

	label := "local APFS snapshots"
	if len(snaps) == 1 {
		label = "local APFS snapshot"
	}

	summary := fmt.Sprintf("%d %s on %s", len(snaps), label, mount)
	if len(details) > 0 {
		summary += " (" + strings.Join(details, ", ") + ")"
	}
	if purgeableBytes >= 100<<20 {
		summary += fmt.Sprintf("; %s volume purgeable may stay pinned after cleanup", fsutil.HumanUintBytes(purgeableBytes))
	} else {
		summary += " — deleted files stay pinned until snapshots thin or expire"
	}

	recCmd := fmt.Sprintf("diskutil apfs listSnapshots %s", mount)
	if tmCount > 0 {
		thinTarget := uint64(10_000_000_000) // 10 GB default request
		if purgeableBytes > thinTarget {
			thinTarget = purgeableBytes
		}
		recCmd = fmt.Sprintf("tmutil thinlocalsnapshots / %d 4", thinTarget)
	}

	ageDays := 0
	if hasAge {
		ageDays = oldestHours / 24
	}

	return []Finding{
		{
			ID:             "apfs-local-snapshots:" + mount,
			Detector:       "apfs-snapshots",
			Category:       "macos_snapshots",
			Tier:           TierReview,
			Kind:           KindRedundant,
			Path:           mount,
			Summary:        summary,
			RecommendedCmd: recCmd,
			LogicalBytes:   int64(purgeableBytes),
			PhysicalBytes:  int64(purgeableBytes),
			ReclaimableEst: 0, // Never inflate SafeFreeableEstBytes; volume purgeable is not guaranteed per-snapshot savings
			AgeDays:        ageDays,
			Meta: map[string]any{
				"mount":                    mount,
				"snapshot_count":           len(snaps),
				"time_machine_count":       tmCount,
				"purgeable_snapshot_count": purgeableCount,
				"volume_purgeable_bytes":   purgeableBytes,
				"oldest_age_hours":         oldestHours,
				"sample_names":             sampleNames,
			},
		},
	}
}

func formatSnapshotAge(hours int) string {
	if hours < 1 {
		return "<1h ago"
	}
	if hours < 48 {
		return fmt.Sprintf("%dh ago", hours)
	}
	return fmt.Sprintf("%dd ago", hours/24)
}
