package update_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"openrouting/internal/update"
)

func TestNewer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.RequestURI() != "/repos/SourcedBytes/OpenSync/releases?per_page=30" {
			t.Errorf("request = %s %s", r.Method, r.URL.RequestURI())
		}
		if r.Header.Get("Accept") != "application/vnd.github+json" || r.UserAgent() != "openroute" {
			t.Errorf("request headers = %v", r.Header)
		}
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Error("request included credentials")
		}
		io.WriteString(w, `[
			{"tag_name":"v0.9.9","body":" Older notes. "},
			{"tag_name":"v1.0.0","draft":true},
			{"tag_name":"v1.1.0","prerelease":true},
			{"tag_name":"v1.2.0-rc.1"},
			{"tag_name":"vv1.2.0"},
			{"tag_name":"0.9.2"},
			{"tag_name":"v0.9.1"},
			{"tag_name":"0.10.0","body":"\r\nNew notes.\r\n\r\n## Downloads\r\nfiles",
			 "html_url":"https://example.org/wrong","published_at":"2026-12-24T12:00:00Z"}
		]`)
	}))
	defer server.Close()

	got, err := (update.Checker{BaseURL: server.URL, HTTP: server.Client()}).Newer(t.Context(), "v0.9.2")
	const base = "https://github.com/SourcedBytes/OpenSync/releases/tag/"
	want := []update.Release{
		{Version: "0.10.0", Notes: "New notes.", URL: base + "0.10.0", Published: time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)},
		{Version: "0.9.9", Notes: "Older notes.", URL: base + "v0.9.9"},
	}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("Newer = (%#v, %v); want %#v", got, err, want)
	}
}

func TestNewerResponseErrors(t *testing.T) {
	for _, tt := range []struct {
		status int
		body   string
		want   []string
	}{
		{http.StatusForbidden, "", []string{"403 Forbidden", "GitHub is limiting requests", "try again later"}},
		{http.StatusTooManyRequests, "", []string{"429 Too Many Requests", "GitHub is limiting requests", "try again later"}},
		{http.StatusBadGateway, "", []string{"502 Bad Gateway"}},
		{http.StatusOK, "[{", []string{"decode GitHub releases"}},
	} {
		t.Run(http.StatusText(tt.status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
				io.WriteString(w, tt.body)
			}))
			defer server.Close()
			_, err := (update.Checker{BaseURL: server.URL}).Newer(t.Context(), "0.9.2")
			for _, want := range tt.want {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("Newer error = %v; want %q", err, want)
				}
			}
		})
	}
}

func TestNewerCancelled(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("unexpected request with cancelled context")
	}))
	defer server.Close()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := (update.Checker{BaseURL: server.URL}).Newer(ctx, "0.9.2"); !errors.Is(err, context.Canceled) {
		t.Fatalf("Newer error = %v; want context.Canceled", err)
	}
}

func TestNewerInvalidCurrent(t *testing.T) {
	if _, err := (update.Checker{BaseURL: ":"}).Newer(t.Context(), "0.9"); err == nil || !strings.Contains(err.Error(), "current version") {
		t.Fatalf("Newer error = %v; want a current version error", err)
	}
}

func TestNotes(t *testing.T) {
	const notes = "Changes\n## Downloads \n````text\n```\n## Downloads\n````\n~~~\n## Downloads\n~~~"
	body := strings.ReplaceAll("\n"+notes+"\n\n## Downloads\nfiles\n", "\n", "\r\n")
	if got := update.Notes(body); got != notes {
		t.Fatalf("Notes = %q; want %q", got, notes)
	}
	if got := update.Notes("\n Changes. \n"); got != "Changes." {
		t.Fatalf("Notes without downloads = %q; want %q", got, "Changes.")
	}
}

func TestCompare(t *testing.T) {
	for _, tt := range []struct {
		a, b string
		want int
	}{{"v0.10.0", "0.9.9", 1}, {"0.9.9", "v0.10.0", -1}, {"v1.2.3", "1.2.3", 0}} {
		if got, err := update.Compare(tt.a, tt.b); err != nil || got != tt.want {
			t.Errorf("Compare(%q, %q) = (%d, %v); want %d", tt.a, tt.b, got, err, tt.want)
		}
	}
	for _, bad := range []string{"1.2", "1.2.3.4", "1..3", "1.2.-3", "1.2.+3", " 1.2.3", "1.2.3+build", "V1.2.3", "1.2.18446744073709551616"} {
		if _, err := update.Compare("1.2.3", bad); err == nil {
			t.Errorf("Compare accepted %q", bad)
		}
	}
}
