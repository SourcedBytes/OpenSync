package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"openrouting/internal/changelog"
	"openrouting/internal/update"
)

func captureUpdateCLI(t *testing.T, n updateNotice, args ...string) (int, string, string) {
	t.Helper()
	var out, stderr bytes.Buffer
	oldOut, oldErr := Stdout, Stderr
	Stdout, Stderr = &out, &stderr
	defer func() { Stdout, Stderr = oldOut, oldErr }()
	code := mainWithUpdate(args, n)
	return code, out.String(), stderr.String()
}

func TestChangelog(t *testing.T) {
	format := func(entry changelog.Entry) string {
		return fmt.Sprintf("openroute %s (%s)\n\n%s\n", entry.Version, entry.Date, entry.Notes)
	}
	current, ok := changelog.For(Version)
	if !ok {
		t.Fatalf("no embedded entry for %s", Version)
	}
	previous, ok := changelog.For("0.9.1")
	if !ok {
		t.Fatal("no embedded entry for 0.9.1")
	}
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"current", nil, format(current)},
		{"explicit", []string{"0.9.1"}, format(previous)},
		{"prefix", []string{"v0.9.1"}, format(previous)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, out, stderr := captureUpdateCLI(t, defaultUpdateNotice(), append([]string{"changelog"}, tc.args...)...)
			if code != 0 || out != tc.want || stderr != "" {
				t.Fatalf("code=%d stdout=%q stderr=%q", code, out, stderr)
			}
		})
	}
	entries := changelog.Entries()
	var all []string
	for i, entry := range entries {
		if i > 0 {
			if order, err := update.Compare(entries[i-1].Version, entry.Version); err != nil || order <= 0 {
				t.Fatalf("embedded releases are not newest first: %s, %s", entries[i-1].Version, entry.Version)
			}
		}
		all = append(all, format(entry))
	}
	code, out, stderr := captureUpdateCLI(t, defaultUpdateNotice(), "changelog", "--all")
	if code != 0 || out != strings.Join(all, "\n") || stderr != "" {
		t.Fatalf("--all: code=%d stdout length=%d stderr=%q", code, len(out), stderr)
	}
	for _, tc := range []struct {
		args []string
		code int
		msg  string
	}{
		{[]string{"changelog", "0.0.0"}, 1, "--all lists available versions"},
		{[]string{"changelog", "--all", Version}, 2, "--all cannot be combined with VERSION"},
	} {
		code, out, stderr := captureUpdateCLI(t, defaultUpdateNotice(), tc.args...)
		if code != tc.code || out != "" || !strings.Contains(stderr, tc.msg) {
			t.Fatalf("%v: code=%d stdout=%q stderr=%q", tc.args, code, out, stderr)
		}
	}
}

func updateFixture(t *testing.T) (updateNotice, *time.Time, *atomic.Int32, string) {
	t.Helper()
	for _, name := range []string{"OPENROUTE_NO_UPDATE_CHECK", "CI", "OPENROUTE_DESKTOP_CLI"} {
		t.Setenv(name, "")
	}
	now := time.Unix(1_800_000_000, 0)
	var calls atomic.Int32
	home := t.TempDir()
	n := updateNotice{
		now: func() time.Time { return now },
		checker: func(context.Context, string) ([]update.Release, error) {
			calls.Add(1)
			return []update.Release{{Version: testNewer, URL: "https://example.invalid"}}, nil
		},
		terminal: func() bool { return true },
		wait:     time.Second,
		home:     func() string { return home },
	}
	return n, &now, &calls, filepath.Join(home, "update-check.json")
}

// testNewer is higher than any version openroute will have, so bumping Version can't break these tests.
const testNewer = "99.0.0"

const testUpdateMessage = "\nopenroute " + testNewer + " is available (you have " + Version + ").\n" +
	"What's new and downloads: https://github.com/" + update.Repository + "/releases/tag/v" + testNewer + "\n"

func TestUpdateNoticeDaily(t *testing.T) {
	n, now, calls, path := updateFixture(t)
	for i, step := range []time.Duration{0, 12 * time.Hour, 12 * time.Hour, time.Second} {
		*now = now.Add(step)
		wantCalls, wantErr := int32(1), ""
		if i == 0 || i == 3 {
			wantErr = testUpdateMessage
		}
		if i == 3 {
			wantCalls = 2
		}
		code, _, stderr := captureUpdateCLI(t, n, "instructions")
		if code != 0 || stderr != wantErr || calls.Load() != wantCalls {
			t.Fatalf("invocation %d: code=%d stderr=%q calls=%d", i, code, stderr, calls.Load())
		}
		if wantErr != "" {
			want := updateState{Checked: now.Unix(), Latest: testNewer, Notified: now.Unix()}
			if got := readUpdateState(path, *now); got != want {
				t.Fatalf("state=%+v, want %+v", got, want)
			}
		}
	}
}

func TestUpdateNoticeSilent(t *testing.T) {
	for _, tc := range []struct {
		name, env, value string
		args             []string
	}{
		{name: "nonterminal"}, {name: "missing home"},
		{name: "disabled", env: "OPENROUTE_NO_UPDATE_CHECK", value: "0"},
		{name: "CI", env: "CI", value: "false"},
		{name: "desktop", env: "OPENROUTE_DESKTOP_CLI", value: "1"},
		{name: "changelog", args: []string{"changelog"}},
		{name: "completion", args: []string{"completion", "bash"}},
		{name: "__complete", args: []string{"__complete", ""}},
		{name: "__completeNoDesc", args: []string{"__completeNoDesc", ""}},
		{name: "help", args: []string{"help", "instructions"}},
		{name: "serve"},
		{name: "long version", args: []string{"--version"}},
		{name: "short version", args: []string{"-v"}},
		{name: "long help", args: []string{"instructions", "--help"}},
		{name: "short help", args: []string{"-h"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n, _, calls, path := updateFixture(t)
			if tc.env != "" {
				t.Setenv(tc.env, tc.value)
			}
			switch tc.name {
			case "nonterminal":
				n.terminal = func() bool { return false }
			case "missing home":
				path = filepath.Join(n.home(), "missing", "update-check.json")
				n.home = func() string { return filepath.Dir(path) }
			case "serve":
				if n.start(&cobra.Command{Use: "serve"}) != nil {
					t.Fatal("serve would run the update check")
				}
				return
			}
			args := tc.args
			if args == nil {
				args = []string{"instructions"}
			}
			_, _, stderr := captureUpdateCLI(t, n, args...)
			if calls.Load() != 0 || strings.Contains(stderr, "is available") {
				t.Fatalf("calls=%d stderr=%q", calls.Load(), stderr)
			}
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatalf("expected no state, stat: %v", err)
			}
		})
	}
}

func TestUpdateNoticeFailed(t *testing.T) {
	n, now, calls, path := updateFixture(t)
	writeUpdateState(path, updateState{Checked: now.Add(-25 * time.Hour).Unix(), Latest: testNewer})
	n.checker = func(context.Context, string) ([]update.Release, error) {
		calls.Add(1)
		return nil, errors.New("offline")
	}
	_, _, first := captureUpdateCLI(t, n, "instructions")
	_, _, second := captureUpdateCLI(t, n, "instructions")
	if first != testUpdateMessage || second != "" || calls.Load() != 1 {
		t.Fatalf("first=%q second=%q calls=%d", first, second, calls.Load())
	}
	if got := readUpdateState(path, *now); got.Checked != now.Unix() || got.Latest != testNewer {
		t.Fatalf("state=%+v", got)
	}
}

func TestUpdateNoticeSlow(t *testing.T) {
	n, now, _, path := updateFixture(t)
	n.wait = 25 * time.Millisecond
	workerDone := make(chan struct{})
	n.checker = func(ctx context.Context, _ string) ([]update.Release, error) {
		defer close(workerDone)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	start := time.Now()
	code, _, stderr := captureUpdateCLI(t, n, "instructions")
	if elapsed := time.Since(start); elapsed < n.wait || elapsed > n.wait+500*time.Millisecond {
		t.Fatalf("elapsed=%s, wait=%s", elapsed, n.wait)
	}
	if got := readUpdateState(path, *now); code != 0 || stderr != "" || got.Checked != now.Unix() {
		t.Fatalf("code=%d stderr=%q state=%+v", code, stderr, got)
	}
	select {
	case <-workerDone:
	case <-time.After(time.Second):
		t.Fatal("checker was not canceled")
	}
}

func TestUpdateNoticeState(t *testing.T) {
	for _, name := range []string{"corrupt", "future checked", "future notified", "invalid latest"} {
		t.Run(name, func(t *testing.T) {
			n, now, calls, path := updateFixture(t)
			state := updateState{Checked: now.Unix(), Latest: testNewer, Notified: now.Unix()}
			wantErr, wantCalls := testUpdateMessage, int32(1)
			switch name {
			case "corrupt":
				if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
					t.Fatal(err)
				}
			case "future checked":
				state.Checked++
			case "future notified":
				state.Notified++
			case "invalid latest":
				state.Latest, state.Notified = testNewer+"/invalid", 0
				wantErr, wantCalls = "", 0
			}
			if name != "corrupt" {
				writeUpdateState(path, state)
			}
			_, _, stderr := captureUpdateCLI(t, n, "instructions")
			if stderr != wantErr || calls.Load() != wantCalls {
				t.Fatalf("stderr=%q calls=%d", stderr, calls.Load())
			}
		})
	}
}

func TestUpdateNoticePreservesCommand(t *testing.T) {
	for _, command := range []string{"instructions", "not-a-command"} {
		t.Run(command, func(t *testing.T) {
			n, _, _, _ := updateFixture(t)
			off := n
			off.terminal = func() bool { return false }
			wantCode, wantOut, wantErr := captureUpdateCLI(t, off, command)
			code, out, stderr := captureUpdateCLI(t, n, command)
			if code != wantCode || out != wantOut || stderr != wantErr+testUpdateMessage {
				t.Fatalf("code=%d want=%d stdout unchanged=%t stderr=%q", code, wantCode, out == wantOut, stderr)
			}
		})
	}
}
