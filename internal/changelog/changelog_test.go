package changelog_test

import (
	"slices"
	"strings"
	"testing"

	"openrouting"
	"openrouting/internal/changelog"
	"openrouting/internal/cli"
	"openrouting/internal/update"
)

func TestParse(t *testing.T) {
	const notes = "### Fixed\n\n````sh\n# comment\n```\n## not a version\n````\n\n- Fixed a bug."
	md := "# Changelog\n\nPreamble\n\n## Unreleased\n\n### Added\n\nSoon\n\n" +
		"## 1.0.0 (2026-12-23)\n\n" + notes + "\n\n## 2.0.0 (2026-12-24)\n\n Second entry. \n"
	want := []changelog.Entry{
		{Version: "1.0.0", Date: "2026-12-23", Notes: notes},
		{Version: "2.0.0", Date: "2026-12-24", Notes: "Second entry."},
	}
	got, err := changelog.Parse(strings.ReplaceAll(md, "\n", "\r\n"))
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("Parse = (%#v, %v); want %#v", got, err, want)
	}
}

func TestParseErrors(t *testing.T) {
	for _, tt := range []struct{ name, md, want string }{
		{"malformed heading", "## 1.2 (2026-12-24)\nnotes", "malformed version heading"},
		{"missing date", "## 1.2.3\nnotes", "malformed version heading"},
		{"invalid date", "## 1.2.3 (2026-02-30)\nnotes", "invalid date"},
		{"duplicate version", "## 1.2.3 (2026-12-23)\nnotes\n## 1.2.3 (2026-12-24)\nmore notes", "duplicate version"},
		{"empty notes before heading", "## 1.2.3 (2026-12-24)\n\n## 1.2.2 (2026-12-23)\nnotes", "empty notes"},
		{"empty notes at end", "## 1.2.3 (2026-12-24)\n \t\n", "empty notes"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := changelog.Parse(tt.md); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Parse error = %v; want %q", err, tt.want)
			}
		})
	}
}

func TestEmbeddedVersion(t *testing.T) {
	entries, err := changelog.Parse(openrouting.Changelog)
	if err != nil {
		t.Fatalf("parse CHANGELOG.md: %v", err)
	}
	if len(entries) == 0 || entries[0].Version != cli.Version {
		t.Fatalf("add notes for version %s to CHANGELOG.md as the first released entry", cli.Version)
	}
	for i := 1; i < len(entries); i++ {
		previous, current := entries[i-1].Version, entries[i].Version
		if order, err := update.Compare(previous, current); err != nil || order <= 0 {
			t.Fatalf("CHANGELOG.md versions are not strictly descending: %s before %s (%v)", previous, current, err)
		}
	}
	if !slices.Equal(changelog.Entries(), entries) {
		t.Fatal("Entries does not match the parsed changelog")
	}
	if entry, ok := changelog.For(cli.Version); !ok || entry != entries[0] {
		t.Fatalf("For(%q) = (%#v, %v); want %#v", cli.Version, entry, ok, entries[0])
	}
	if _, ok := changelog.For("missing"); ok {
		t.Fatal("For found a missing version")
	}
}
