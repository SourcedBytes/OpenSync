package chat

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"
)

func TestDriverArgs(t *testing.T) {
	claude := []string{"-p", "--output-format", "stream-json", "--input-format", "stream-json", "--verbose", "--include-partial-messages"}
	claudeRead := []string{"--allowedTools", "Read,Grep,Glob", "--disallowedTools", "Edit,Write,NotebookEdit,Bash"}
	claudeEdit := []string{"--permission-mode", "acceptEdits", "--allowedTools", "Read,Grep,Glob,Edit,Write,Bash"}
	for _, tt := range []struct {
		name string
		spec Spec
		want []string
	}{
		{"claude new read", Spec{Backend: "claude", Mode: "read", Model: "opus", SessionID: "id"}, slices.Concat(claude, []string{"--model", "opus"}, claudeRead, []string{"--session-id", "id"})},
		{"claude new edit", Spec{Backend: "claude", Mode: "edit"}, slices.Concat(claude, claudeEdit)},
		{"claude resume read", Spec{Backend: "claude", Mode: "read", Resume: true, SessionID: "id"}, slices.Concat(claude, claudeRead, []string{"--resume", "id"})},
		{"claude resume edit", Spec{Backend: "claude", Mode: "edit", Resume: true, SessionID: "id"}, slices.Concat(claude, claudeEdit, []string{"--resume", "id"})},
		{"codex new read", Spec{Backend: "codex", Mode: "read", Model: "gpt"}, []string{"exec", "--json", "--skip-git-repo-check", "-m", "gpt", "--sandbox", "read-only", "-c", `approval_policy="never"`, "-"}},
		{"codex new edit", Spec{Backend: "codex", Mode: "edit"}, []string{"exec", "--json", "--skip-git-repo-check", "--sandbox", "workspace-write", "-c", `approval_policy="never"`, "-"}},
		{"codex resume read", Spec{Backend: "codex", Mode: "read", Resume: true, SessionID: "id"}, []string{"exec", "resume", "--json", "--skip-git-repo-check", "-c", `sandbox_mode="read-only"`, "-c", `approval_policy="never"`, "id", "-"}},
		{"codex resume edit", Spec{Backend: "codex", Mode: "edit", Model: "gpt", Resume: true, SessionID: "id"}, []string{"exec", "resume", "--json", "--skip-git-repo-check", "-m", "gpt", "-c", `sandbox_mode="workspace-write"`, "-c", `approval_policy="never"`, "id", "-"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := Args(tt.spec); !slices.Equal(got, tt.want) {
				t.Fatalf("Args = %q, want %q", got, tt.want)
			}
		})
	}
}

// driverTimeout only guards against a hang. macOS checks every new executable on
// its first run, which can take seconds on a busy machine. It stays below the
// fake CLIs' 30-second sleeps, so a turn that isn't stopped still fails.
const driverTimeout = 20 * time.Second

func startFakeTurn(t *testing.T, spec Spec, prompt, script string) *Run {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("requires sh")
	}
	spec.Bin = filepath.Join(t.TempDir(), "fake-cli")
	if err := os.WriteFile(spec.Bin, []byte("#!/bin/sh\nset -e\n"+script), 0700); err != nil {
		t.Fatal(err)
	}
	r, err := StartTurn(spec, prompt)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Stop)
	return r
}

func collectDriverEvents(t *testing.T, r *Run) []Event {
	t.Helper()
	timer := time.NewTimer(driverTimeout)
	defer timer.Stop()
	var events []Event
	for {
		select {
		case event, ok := <-r.Events():
			if !ok {
				return events
			}
			events = append(events, event)
		case <-timer.C:
			t.Fatalf("events did not close: %+v", events)
		}
	}
}

func TestDriverClaudeSteer(t *testing.T) {
	r := startFakeTurn(t, Spec{Backend: "claude"}, "initial\n\"prompt\"", `
read_user() {
    IFS= read -r line
    case "$line" in
        '{"message":{"content":['*'],"role":"user"},"type":"user"}') ;;
        *) printf '%s\n' 'invalid user message' >&2; exit 1 ;;
    esac
    content=${line#*\"content\":}
    content=${content%,\"role\":\"user\"*}
    printf '{"type":"assistant","message":{"content":%s}}\n' "$content"
}
read_user
read_user
# Hold both results until the steer arrives, then wait for the driver to close stdin.
printf '%s\n' '{"type":"result","subtype":"success"}' '{"type":"result","subtype":"success"}'
while IFS= read -r line; do :; done
`)
	select {
	case got := <-r.Events():
		if want := (Event{Kind: KindText, Text: "initial\n\"prompt\""}); got != want {
			t.Fatalf("first event = %+v, want %+v", got, want)
		}
	case <-time.After(driverTimeout):
		t.Fatal("no event for initial prompt")
	}
	if err := r.Steer("steered"); err != nil {
		t.Fatal(err)
	}
	want := []Event{{Kind: KindText, Text: "steered"}, {Kind: KindDone}, {Kind: KindDone}}
	if got := collectDriverEvents(t, r); !slices.Equal(got, want) || r.Stopped() {
		t.Fatalf("events = %+v, stopped = %v; want %+v and a natural exit", got, r.Stopped(), want)
	}
}

func TestDriverCodex(t *testing.T) {
	r := startFakeTurn(t, Spec{Backend: "codex"}, "question", `
IFS= read -r prompt || [ -n "$prompt" ]
[ "$prompt" = question ]
printf '%s\n' '{"type":"thread.started","thread_id":"thread"}' \
    '{"type":"item.completed","item":{"type":"agent_message","text":"answer"}}' \
    '{"type":"turn.completed","usage":{"input_tokens":7,"cached_input_tokens":2,"output_tokens":3}}'
`)
	if err := r.Steer("ignored"); !errors.Is(err, ErrCannotSteer) {
		t.Fatalf("Steer error = %v, want ErrCannotSteer", err)
	}
	want := []Event{
		{Kind: KindSession, SessionID: "thread"},
		{Kind: KindText, Text: "answer"},
		{Kind: KindUsage, Usage: Usage{Input: 5, CacheRead: 2, Output: 3}},
		{Kind: KindDone},
	}
	if got := collectDriverEvents(t, r); !slices.Equal(got, want) || r.Used() != 10 {
		t.Fatalf("events = %+v, used = %d; want %+v and 10", got, r.Used(), want)
	}
}

func TestDriverExitError(t *testing.T) {
	r := startFakeTurn(t, Spec{Backend: "codex"}, "", `
printf '%s\n' 'first warning' 'last stderr line' >&2
exit 7
`)
	want := []Event{{Kind: KindError, Error: "last stderr line"}}
	if got := collectDriverEvents(t, r); !slices.Equal(got, want) {
		t.Fatalf("events = %+v, want %+v", got, want)
	}
}

func TestDriverBudget(t *testing.T) {
	start := time.Now()
	r := startFakeTurn(t, Spec{Backend: "claude", BudgetLeft: 1000}, "prompt", `
IFS= read -r line
printf '%s\n' '{"type":"assistant","message":{"id":"a","usage":{"input_tokens":400}}}' \
    '{"type":"assistant","message":{"id":"b","usage":{"output_tokens":600}}}'
exec sleep 30
`)
	want := []Event{
		{Kind: KindUsage, Usage: Usage{Input: 400}},
		{Kind: KindUsage, Usage: Usage{Output: 600}},
		{Kind: KindError, Error: "token budget reached"},
	}
	if got := collectDriverEvents(t, r); !slices.Equal(got, want) || !r.Stopped() || r.Used() != 1000 {
		t.Fatalf("events = %+v, stopped = %v, used = %d; want %+v, stopped, and 1000", got, r.Stopped(), r.Used(), want)
	}
	if elapsed := time.Since(start); elapsed >= driverTimeout {
		t.Fatalf("budget stop took %s, want under %s", elapsed, driverTimeout)
	}
}

func TestDriverStop(t *testing.T) {
	r := startFakeTurn(t, Spec{Backend: "codex"}, "", "exec sleep 30\n")
	r.Stop()
	events := collectDriverEvents(t, r)
	if !r.Stopped() {
		t.Fatal("run was not marked stopped")
	}
	for _, e := range events {
		if e.Kind == KindError {
			t.Fatalf("a stopped run reported an error: %+v", e)
		}
	}
}
