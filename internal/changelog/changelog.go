// Package changelog reads the notes for each openroute version from CHANGELOG.md.
package changelog

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"openrouting"
)

// Entry holds the date and notes for a changelog version.
type Entry struct{ Version, Date, Notes string }

var versionHeading = regexp.MustCompile(`^##[ \t]+([0-9]+\.[0-9]+\.[0-9]+) \(([0-9]{4}-[0-9]{2}-[0-9]{2})\)$`)

// Parse reads released versions in file order.
func Parse(md string) ([]Entry, error) {
	lines := strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n")
	var entries []Entry
	seen := make(map[string]bool)
	var entry Entry
	var start, fence int
	finish := func(end int) error {
		if entry.Version == "" {
			return nil
		}
		entry.Notes = strings.TrimSpace(strings.Join(lines[start:end], "\n"))
		if entry.Notes == "" {
			return fmt.Errorf("changelog line %d: version %s has empty notes", start, entry.Version)
		}
		entries = append(entries, entry)
		return nil
	}
	for i, raw := range lines {
		line := strings.TrimRight(raw, " \t")
		marker := strings.TrimLeft(line, " ")
		rest := strings.TrimLeft(marker, "`")
		if n := len(marker) - len(rest); n >= 3 && len(line)-len(marker) <= 3 {
			if fence == 0 && !strings.Contains(rest, "`") {
				fence = n
			} else if fence != 0 && n >= fence && rest == "" {
				fence = 0
			}
			continue
		}
		if fence != 0 || !(line == "##" || strings.HasPrefix(line, "## ") || strings.HasPrefix(line, "##\t")) {
			continue
		}
		if err := finish(i); err != nil {
			return nil, err
		}
		entry = Entry{}
		if strings.TrimSpace(line[2:]) == "Unreleased" {
			continue
		}
		parts := versionHeading.FindStringSubmatch(line)
		if parts == nil {
			return nil, fmt.Errorf("changelog line %d: malformed version heading %q", i+1, line)
		}
		if _, err := time.Parse(time.DateOnly, parts[2]); err != nil {
			return nil, fmt.Errorf("changelog line %d: invalid date: %w", i+1, err)
		}
		if seen[parts[1]] {
			return nil, fmt.Errorf("changelog line %d: duplicate version %s", i+1, parts[1])
		}
		seen[parts[1]] = true
		entry = Entry{Version: parts[1], Date: parts[2]}
		start = i + 1
	}
	if err := finish(len(lines)); err != nil {
		return nil, err
	}
	return entries, nil
}

var embedded = sync.OnceValues(func() ([]Entry, error) { return Parse(openrouting.Changelog) })

// Entries returns the embedded releases, or no entries if parsing fails.
func Entries() []Entry {
	entries, err := embedded()
	if err != nil {
		return nil
	}
	return slices.Clone(entries)
}

// For looks up an embedded release by version.
func For(version string) (Entry, bool) {
	for _, entry := range Entries() {
		if entry.Version == version {
			return entry, true
		}
	}
	return Entry{}, false
}
