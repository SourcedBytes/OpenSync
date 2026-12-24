// Package update looks for newer openroute releases on GitHub.
package update

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Repository is the GitHub repository for openroute releases.
const Repository = "SourcedBytes/OpenSync"

// Release describes a published version.
type Release struct {
	Version, Notes, URL string
	Published           time.Time
}

// Checker fetches releases from GitHub by default.
type Checker struct {
	BaseURL string
	HTTP    *http.Client
}

// Newer returns stable releases newer than current, newest first.
func (c Checker) Newer(ctx context.Context, current string) ([]Release, error) {
	if _, err := parseVersion(current); err != nil {
		return nil, fmt.Errorf("current version: %w", err)
	}
	base := c.BaseURL
	if base == "" {
		base = "https://api.github.com"
	}
	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	endpoint := strings.TrimRight(base, "/") + "/repos/" + Repository + "/releases?per_page=30"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("create GitHub release request: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "openroute")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch GitHub releases: %w", err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusForbidden, http.StatusTooManyRequests:
		return nil, fmt.Errorf("GitHub is limiting requests (%s); try again later", resp.Status)
	default:
		return nil, fmt.Errorf("GitHub releases: %s", resp.Status)
	}
	var remote []struct {
		Tag        string    `json:"tag_name"`
		Body       string    `json:"body"`
		Published  time.Time `json:"published_at"`
		Draft      bool      `json:"draft"`
		Prerelease bool      `json:"prerelease"`
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("read GitHub releases: %w", err)
	}
	if err := json.Unmarshal(body, &remote); err != nil {
		return nil, fmt.Errorf("decode GitHub releases: %w", err)
	}
	var releases []Release
	for _, item := range remote {
		if item.Draft || item.Prerelease {
			continue
		}
		if order, err := Compare(item.Tag, current); err != nil || order <= 0 {
			continue
		}
		releases = append(releases, Release{
			Version:   strings.TrimPrefix(item.Tag, "v"),
			Notes:     Notes(item.Body),
			URL:       "https://github.com/" + Repository + "/releases/tag/" + item.Tag,
			Published: item.Published,
		})
	}
	slices.SortStableFunc(releases, func(a, b Release) int {
		order, _ := Compare(b.Version, a.Version)
		return order
	})
	return releases, nil
}

// Notes returns the release notes before the downloads heading.
func Notes(body string) string {
	lines := strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
	var fence string
	for i, line := range lines {
		if fence == "" && line == "## Downloads" {
			return strings.TrimSpace(strings.Join(lines[:i], "\n"))
		}
		marker := strings.TrimLeft(line, " ")
		if len(line)-len(marker) > 3 || !(strings.HasPrefix(marker, "```") || strings.HasPrefix(marker, "~~~")) {
			continue
		}
		rest := strings.TrimLeft(marker, marker[:1])
		if fence == "" && (marker[0] == '~' || !strings.Contains(rest, "`")) {
			fence = marker[:len(marker)-len(rest)]
		} else if fence != "" && strings.HasPrefix(marker, fence) && strings.TrimSpace(rest) == "" {
			fence = ""
		}
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// Compare compares numeric versions with an optional leading v.
func Compare(a, b string) (int, error) {
	left, err := parseVersion(a)
	if err != nil {
		return 0, err
	}
	right, err := parseVersion(b)
	if err != nil {
		return 0, err
	}
	for i, n := range left {
		if order := cmp.Compare(n, right[i]); order != 0 {
			return order, nil
		}
	}
	return 0, nil
}

func parseVersion(version string) ([3]uint64, error) {
	var number [3]uint64
	parts := strings.Split(strings.TrimPrefix(version, "v"), ".")
	if len(parts) != len(number) {
		return number, fmt.Errorf("invalid version %q: expected X.Y.Z", version)
	}
	for i, part := range parts {
		n, err := strconv.ParseUint(part, 10, 64)
		if err != nil {
			return number, fmt.Errorf("invalid version %q: %w", version, err)
		}
		number[i] = n
	}
	return number, nil
}
