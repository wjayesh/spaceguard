package update

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/wjayesh/spaceguard/internal/config"
)

const (
	RepoSlug      = "wjayesh/spaceguard"
	CheckInterval = 24 * time.Hour
)

type Cache struct {
	CheckedAt     time.Time `json:"checked_at"`
	LatestVersion string    `json:"latest_version"`
	ReleaseURL    string    `json:"release_url"`
}

type CheckResult struct {
	CurrentVersion  string `json:"current_version"`
	LatestVersion   string `json:"latest_version,omitempty"`
	UpdateAvailable bool   `json:"update_available"`
	ReleaseURL      string `json:"release_url,omitempty"`
	CheckedAt       string `json:"checked_at,omitempty"`
}

func cachePath() string {
	return filepath.Join(config.StateDir(), "update_check.json")
}

// CheckIfDue returns an update notice using a 24h local cache. Never returns an error or blocks >1.5s.
func CheckIfDue(currentVersion string, force bool) CheckResult {
	res := CheckResult{CurrentVersion: currentVersion}
	var cached Cache
	if b, err := os.ReadFile(cachePath()); err == nil {
		_ = json.Unmarshal(b, &cached)
	}

	if !force && !cached.CheckedAt.IsZero() && time.Since(cached.CheckedAt) < CheckInterval {
		return buildResult(currentVersion, cached)
	}

	// Non-blocking quick check against GitHub latest release API (1.5s timeout)
	client := &http.Client{Timeout: 1500 * time.Millisecond}
	req, err := http.NewRequest("GET", fmt.Sprintf("https://api.github.com/repos/%s/releases/latest", RepoSlug), nil)
	if err != nil {
		return buildResult(currentVersion, cached)
	}
	req.Header.Set("User-Agent", "spaceguard/"+currentVersion)
	req.Header.Set("Accept", "application/vnd.github+json")

	resp, err := client.Do(req)
	now := time.Now().UTC()
	if err != nil || resp == nil {
		// Record attempt timestamp so offline machines don't retry on every CLI call
		cached.CheckedAt = now
		saveCache(cached)
		return res
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusOK {
		var payload struct {
			TagName string `json:"tag_name"`
			HTMLURL string `json:"html_url"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&payload); err == nil && payload.TagName != "" {
			cached.LatestVersion = strings.TrimPrefix(payload.TagName, "v")
			cached.ReleaseURL = payload.HTMLURL
		}
	}
	cached.CheckedAt = now
	saveCache(cached)
	return buildResult(currentVersion, cached)
}

func buildResult(current string, c Cache) CheckResult {
	cur := strings.TrimPrefix(strings.TrimSpace(current), "v")
	lat := strings.TrimPrefix(strings.TrimSpace(c.LatestVersion), "v")
	avail := lat != "" && cur != "" && lat != cur && isNewerSemver(lat, cur)
	checkedStr := ""
	if !c.CheckedAt.IsZero() {
		checkedStr = c.CheckedAt.Format(time.RFC3339)
	}
	return CheckResult{
		CurrentVersion:  cur,
		LatestVersion:   lat,
		UpdateAvailable: avail,
		ReleaseURL:      c.ReleaseURL,
		CheckedAt:       checkedStr,
	}
}

func isNewerSemver(a, b string) bool {
	pa := strings.Split(a, ".")
	pb := strings.Split(b, ".")
	for i := 0; i < 3; i++ {
		var va, vb int
		if i < len(pa) {
			fmt.Sscanf(pa[i], "%d", &va)
		}
		if i < len(pb) {
			fmt.Sscanf(pb[i], "%d", &vb)
		}
		if va != vb {
			return va > vb
		}
	}
	return false
}

func saveCache(c Cache) {
	_ = os.MkdirAll(config.StateDir(), 0o755)
	if b, err := json.MarshalIndent(c, "", "  "); err == nil {
		_ = os.WriteFile(cachePath(), append(b, '\n'), 0o644)
	}
}
