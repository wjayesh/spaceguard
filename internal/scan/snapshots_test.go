package scan

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/wjayesh/spaceguard/internal/fsutil"
)

func TestParseDiskutilSnapshotsPlistAndFilterBootSnapshot(t *testing.T) {
	now := time.Date(2026, 12, 9, 18, 0, 0, 0, time.Local)

	// 1. Sealed macOS boot snapshot on / must be filtered out as non-actionable.
	rootPlist := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Snapshots</key>
	<array>
		<dict>
			<key>LimitingContainerShrink</key>
			<true/>
			<key>Purgeable</key>
			<false/>
			<key>SnapshotName</key>
			<string>com.apple.os.update-5EAEB3CC027918533FF72C50AB959F1FB19B7F17D4D1B9C09329E5C04E193F54</string>
			<key>SnapshotUUID</key>
			<string>457521E2-2181-49D4-B111-AD69FC307B18</string>
			<key>SnapshotXID</key>
			<integer>22792487</integer>
		</dict>
	</array>
</dict>
</plist>`

	parsedRoot, err := parseDiskutilSnapshotsPlist([]byte(rootPlist), "/", now)
	if err != nil {
		t.Fatalf("parse root plist: %v", err)
	}
	if len(parsedRoot) != 1 || parsedRoot[0].Source != "os_update" || parsedRoot[0].Purgeable {
		t.Fatalf("unexpected parsed root snapshot: %+v", parsedRoot)
	}
	if actionable := filterActionableSnapshots(parsedRoot); len(actionable) != 0 {
		t.Fatalf("expected sealed OS boot snapshot on / to be ignored, got %+v", actionable)
	}

	// 2. Data volume with Time Machine + third-party backup snapshots.
	dataPlist := `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0">
<dict>
	<key>Snapshots</key>
	<array>
		<dict>
			<key>LimitingContainerShrink</key>
			<true/>
			<key>Purgeable</key>
			<true/>
			<key>SnapshotName</key>
			<string>com.apple.TimeMachine.2026-12-08-180000.local</string>
			<key>SnapshotUUID</key>
			<string>11111111-2222-3333-4444-555555555555</string>
			<key>SnapshotXID</key>
			<integer>99001</integer>
		</dict>
		<dict>
			<key>LimitingContainerShrink</key>
			<false/>
			<key>Purgeable</key>
			<false/>
			<key>SnapshotName</key>
			<string>com.bombich.ccc.2026-12-09-120000</string>
			<key>SnapshotUUID</key>
			<string>AAAAAAAA-BBBB-CCCC-DDDD-EEEEEEEEEEEE</string>
			<key>SnapshotXID</key>
			<integer>99050</integer>
		</dict>
	</array>
</dict>
</plist>`

	snaps, err := parseDiskutilSnapshotsPlist([]byte(dataPlist), "/System/Volumes/Data", now)
	if err != nil {
		t.Fatalf("parse data plist: %v", err)
	}
	snaps = filterActionableSnapshots(snaps)
	if len(snaps) != 2 {
		t.Fatalf("expected 2 actionable snapshots, got %d: %+v", len(snaps), snaps)
	}
	if snaps[0].Source != "time_machine" || !snaps[0].Purgeable || snaps[0].AgeHours != 24 || snaps[0].XID != 99001 {
		t.Fatalf("unexpected Time Machine snapshot: %+v", snaps[0])
	}
	if snaps[1].Source != "apfs" || snaps[1].Purgeable || snaps[1].AgeHours != 6 {
		t.Fatalf("unexpected third-party APFS snapshot: %+v", snaps[1])
	}
}

func TestParseTmutilSnapshots(t *testing.T) {
	now := time.Date(2026, 12, 9, 18, 0, 0, 0, time.Local)
	raw := `Snapshots for volume group containing disk /System/Volumes/Data:
com.apple.TimeMachine.2026-12-09-150000.local
com.apple.TimeMachine.2026-12-09-170000.local
`
	snaps := parseTmutilSnapshots(raw, "/System/Volumes/Data", now)
	if len(snaps) != 2 {
		t.Fatalf("expected 2 tmutil snapshots, got %d: %+v", len(snaps), snaps)
	}
	if snaps[0].AgeHours != 3 || !snaps[0].Purgeable || snaps[0].Source != "time_machine" {
		t.Fatalf("unexpected first tmutil snapshot: %+v", snaps[0])
	}
	if snaps[1].AgeHours != 1 {
		t.Fatalf("expected 1h age on second snapshot, got %+v", snaps[1])
	}
}

func TestBuildSnapshotFindings(t *testing.T) {
	// Empty -> nil
	if got := buildSnapshotFindings(nil, "/System/Volumes/Data", 5<<30); len(got) != 0 {
		t.Fatalf("expected no findings when no snapshots exist, got %+v", got)
	}

	// Time Machine snapshots with volume purgeable space
	snaps := []APFSSnapshotInfo{
		{
			Name:      "com.apple.TimeMachine.2026-12-08-120000.local",
			Mount:     "/System/Volumes/Data",
			Source:    "time_machine",
			Purgeable: true,
			CreatedAt: "2026-12-08T12:00:00Z",
			AgeHours:  30,
		},
		{
			Name:      "com.apple.TimeMachine.2026-12-09-160000.local",
			Mount:     "/System/Volumes/Data",
			Source:    "time_machine",
			Purgeable: true,
			CreatedAt: "2026-12-09T16:00:00Z",
			AgeHours:  2,
		},
	}
	purge := uint64(18) << 30
	findings := buildSnapshotFindings(snaps, "/System/Volumes/Data", purge)
	if len(findings) != 1 {
		t.Fatalf("expected 1 finding, got %d", len(findings))
	}
	f := findings[0]
	if f.Detector != "apfs-snapshots" || f.Tier != TierReview || f.Kind != KindRedundant {
		t.Fatalf("unexpected finding metadata: %+v", f)
	}
	if f.ReclaimableEst != 0 {
		t.Fatalf("expected ReclaimableEst=0 for TierReview snapshot finding, got %d", f.ReclaimableEst)
	}
	if f.PhysicalBytes != int64(purge) {
		t.Fatalf("expected PhysicalBytes=%d, got %d", purge, f.PhysicalBytes)
	}
	if !strings.HasPrefix(f.RecommendedCmd, "tmutil thinlocalsnapshots / ") {
		t.Fatalf("expected tmutil thinlocalsnapshots recommendation, got %q", f.RecommendedCmd)
	}
	if !strings.Contains(f.Summary, "2 local APFS snapshots") || !strings.Contains(f.Summary, "2 Time Machine") {
		t.Fatalf("unexpected summary: %q", f.Summary)
	}

	// Non-TM APFS snapshot only -> diskutil recommendation, not tmutil
	other := []APFSSnapshotInfo{
		{Name: "com.bombich.ccc.123", Mount: "/System/Volumes/Data", Source: "apfs", Purgeable: false},
	}
	otherFindings := buildSnapshotFindings(other, "/System/Volumes/Data", 0)
	if len(otherFindings) != 1 || !strings.HasPrefix(otherFindings[0].RecommendedCmd, "diskutil apfs listSnapshots ") {
		t.Fatalf("expected diskutil recommendation for non-TM snapshot, got %+v", otherFindings)
	}
}

func TestScanAPFSSnapshotsLiveDarwin(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	disk, err := fsutil.GetDiskStats(home)
	if err != nil {
		t.Fatalf("GetDiskStats failed: %v", err)
	}
	if disk.TotalBytes == 0 {
		t.Fatalf("expected non-zero TotalBytes, got %+v", disk)
	}
	if disk.PurgeableBytes > disk.TotalBytes {
		t.Fatalf("purgeable bytes (%d) exceeded total bytes (%d)", disk.PurgeableBytes, disk.TotalBytes)
	}

	// Live call against real macOS diskutil + tmutil must succeed cleanly and never flag
	// the sealed root com.apple.os.update-* snapshot.
	snaps, findings := ScanAPFSSnapshots(disk.PurgeableBytes)
	for _, s := range snaps {
		if s.Source == "os_update" && !s.Purgeable && s.Mount == "/" {
			t.Fatalf("sealed root boot snapshot should never be returned: %+v", s)
		}
	}
	if len(snaps) == 0 && len(findings) != 0 {
		t.Fatalf("expected 0 findings when 0 snapshots exist, got %+v", findings)
	}
	if len(snaps) > 0 && len(findings) != 1 {
		t.Fatalf("expected 1 finding when %d snapshots exist, got %d", len(snaps), len(findings))
	}
}
