// Package domain holds the updater types and pure version rules.
package domain

import (
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/Masterminds/semver/v3"
)

const (
	// DefaultReleaseURL is the primary release repository base URL.
	DefaultReleaseURL = "https://api.github.com"
	// DefaultRepoSlug is the default repository slug for Orbit CLI releases.
	DefaultRepoSlug = "manovaspace/orbit-cli"
	// DefaultCacheFile is the default file path for caching update checks.
	DefaultCacheFile = "~/.orbit/update-check.json"
	// DefaultTTL is the default cache validity duration (24 hours).
	DefaultTTL = 24 * time.Hour
)

// ReleaseInfo contains metadata about a published release.
type ReleaseInfo struct {
	Version      string    `json:"version"`
	TagName      string    `json:"tag_name"`
	AssetURL     string    `json:"asset_url"`
	ReleaseNotes string    `json:"release_notes"`
	PublishedAt  time.Time `json:"published_at"`
}

// UpdateCheckResult represents the outcome of checking for available updates.
type UpdateCheckResult struct {
	CurrentVersion string       `json:"current_version"`
	LatestVersion  string       `json:"latest_version"`
	HasUpdate      bool         `json:"has_update"`
	Release        *ReleaseInfo `json:"release,omitempty"`
	CheckedAt      time.Time    `json:"checked_at,omitempty"`
}

// IsNewerVersion returns true if target represents a newer semver version than current.
// Handles "v" prefixes and "dev" versions gracefully.
func IsNewerVersion(current, target string) bool {
	cur := strings.TrimSpace(current)
	tgt := strings.TrimSpace(target)

	isCurDev := cur == "" || strings.EqualFold(cur, "dev") || strings.HasPrefix(strings.ToLower(cur), "dev")
	isTgtDev := tgt == "" || strings.EqualFold(tgt, "dev") || strings.HasPrefix(strings.ToLower(tgt), "dev")

	if isTgtDev {
		return false
	}

	if isCurDev {
		// If current is dev, any valid semver release is newer
		_, err := semver.NewVersion(tgt)
		return err == nil
	}

	curVer, errCur := semver.NewVersion(cur)
	tgtVer, errTgt := semver.NewVersion(tgt)

	if errCur != nil || errTgt != nil {
		return false
	}

	return tgtVer.GreaterThan(curVer)
}

// IsLoopbackHost reports whether host refers to a local loopback address.
func IsLoopbackHost(host string) bool {
	h := strings.TrimSpace(host)
	if strings.EqualFold(h, "localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// IsTrustedGitHubAPIURL reports whether rawURL points to https://api.github.com
// (default HTTPS port or 443) without embedded userinfo.
func IsTrustedGitHubAPIURL(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil || u.User != nil {
		return false
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return false
	}
	if !strings.EqualFold(u.Hostname(), "api.github.com") {
		return false
	}
	port := u.Port()
	return port == "" || port == "443"
}

// ValidateReleaseAPIURL enforces HTTPS for remote release endpoints while
// permitting plain HTTP on loopback addresses for local tests.
func ValidateReleaseAPIURL(rawURL string) error {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return fmt.Errorf("release API URL must be a valid absolute URL")
	}
	if u.User != nil {
		return fmt.Errorf("release API URL must not contain userinfo")
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return nil
	case "http":
		if IsLoopbackHost(u.Hostname()) {
			return nil
		}
		return fmt.Errorf("release API URL must use https scheme for non-loopback host %q", u.Hostname())
	default:
		return fmt.Errorf("release API URL must use https scheme, got %q", u.Scheme)
	}
}

// ResolveAPIEndpoint constructs the full release API URL based on apiURL and repoSlug.
func ResolveAPIEndpoint(apiURL, repoSlug string) string {
	if apiURL == "" {
		apiURL = DefaultReleaseURL
	}
	if repoSlug == "" {
		repoSlug = DefaultRepoSlug
	}

	trimmed := strings.TrimSuffix(apiURL, "/")

	if strings.HasSuffix(trimmed, "/releases/latest") {
		return trimmed
	}

	if strings.EqualFold(trimmed, "github.com") {
		return fmt.Sprintf("https://api.github.com/repos/%s/releases/latest", repoSlug)
	}

	if u, err := url.Parse(trimmed); err == nil && u.Host != "" && u.User == nil && strings.EqualFold(u.Scheme, "https") {
		host := strings.ToLower(u.Hostname())
		if host == "github.com" && (u.Path == "" || u.Path == "/") {
			return fmt.Sprintf("https://api.github.com/repos/%s/releases/latest", repoSlug)
		}
		if host == "api.github.com" {
			return fmt.Sprintf("%s/repos/%s/releases/latest", trimmed, repoSlug)
		}
	}

	if strings.HasSuffix(trimmed, "/api/v1") || strings.Contains(trimmed, "/api/v1/") {
		return fmt.Sprintf("%s/repos/%s/releases/latest", trimmed, repoSlug)
	}

	return fmt.Sprintf("%s/api/v1/repos/%s/releases/latest", trimmed, repoSlug)
}

// ExtractReleaseHighlights parses markdown release notes body and returns up to maxCount
// clean summary bullet points for CLI display.
func ExtractReleaseHighlights(body string, maxCount int) []string {
	if maxCount <= 0 {
		maxCount = 5
	}
	var highlights []string
	lines := strings.Split(body, "\n")

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "---") {
			continue
		}

		var item string
		if strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "* ") || strings.HasPrefix(trimmed, "+ ") {
			item = strings.TrimSpace(trimmed[2:])
		} else if strings.HasPrefix(trimmed, "• ") {
			item = strings.TrimSpace(strings.TrimPrefix(trimmed, "• "))
		}

		if item != "" {
			// Clean up markdown formatting for clean terminal rendering
			item = strings.ReplaceAll(item, "**", "")
			item = strings.ReplaceAll(item, "__", "")
			item = strings.ReplaceAll(item, "`", "")
			highlights = append(highlights, item)
			if len(highlights) >= maxCount {
				break
			}
		}
	}

	// Fallback if no bullet items found: extract first non-header paragraphs
	if len(highlights) == 0 {
		for _, line := range lines {
			trimmed := strings.TrimSpace(line)
			if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "---") || strings.HasPrefix(trimmed, "```") {
				continue
			}
			clean := strings.ReplaceAll(trimmed, "**", "")
			clean = strings.ReplaceAll(clean, "__", "")
			clean = strings.ReplaceAll(clean, "`", "")
			highlights = append(highlights, clean)
			if len(highlights) >= maxCount {
				break
			}
		}
	}

	return highlights
}
