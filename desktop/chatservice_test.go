package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"openrouting/internal/chat"
	"openrouting/internal/projects"
)

func chatTestProject(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if _, err := projects.Resolve(root, true); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestChatServiceResolve(t *testing.T) {
	home := t.TempDir()
	t.Setenv("OPENROUTING_HOME", home)
	root := chatTestProject(t)
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(`{
		"backends": {"codex-2": {"extends": "codex", "env": {"CODEX_HOME": "~/.codex-2"}}}
	}`), 0600); err != nil {
		t.Fatal(err)
	}
	svc := NewChatService()
	target, err := svc.manager.Resolve(root, "codex-2")
	if err != nil {
		t.Fatal(err)
	}
	userHome, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	wantHome := userHome + "/.codex-2" // Only the ~ is replaced.
	if target.CLI != "codex" || target.Bin != "codex" || target.Home != wantHome ||
		!slices.Equal(target.Env, []string{"CODEX_HOME=" + wantHome}) || !slices.Contains(target.LimitPatterns, "usage limit") {
		t.Fatalf("unexpected target: %+v", target)
	}
	if _, err := svc.manager.Resolve(root, "opencode"); err == nil || err.Error() != "chats support Claude Code and Codex accounts only" {
		t.Fatalf("unsupported account error = %v", err)
	}
}

func TestChatServiceNewAndList(t *testing.T) {
	t.Setenv("OPENROUTING_HOME", t.TempDir())
	root, other := chatTestProject(t), chatTestProject(t)
	svc := NewChatService()
	if _, err := svc.New(root, "codex", "invalid", 0); err == nil {
		t.Fatal("New accepted an invalid mode")
	}
	first, err := svc.New(root, "codex", "read", 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.New(other, "claude", "edit", 0); err != nil {
		t.Fatal(err)
	}
	filtered, err := svc.List(root)
	if err != nil || len(filtered) != 1 || filtered[0].ID != first.Chat.ID || filtered[0].Project != root {
		t.Fatalf("List(%q) = %+v, %v", root, filtered, err)
	}
	all, err := svc.List("")
	if err != nil || len(all) != 2 {
		t.Fatalf("List(\"\") = %+v, %v", all, err)
	}
}

type chatTestRunner struct{ events <-chan chat.Event }

func (r chatTestRunner) Events() <-chan chat.Event { return r.events }
func (chatTestRunner) Steer(string) error          { return nil }
func (chatTestRunner) Stop()                       {}
func (chatTestRunner) Stopped() bool               { return false }

func TestChatServiceSendEmitsEvents(t *testing.T) {
	t.Setenv("OPENROUTING_HOME", t.TempDir())
	root := chatTestProject(t)
	svc := NewChatService()
	events := make(chan ChatEvent, 1)
	states := make(chan chat.ChatState, 1)
	svc.emit = func(name string, data any) {
		switch name {
		case "chat:event":
			events <- data.(ChatEvent)
		case "chat:state":
			states <- data.(chat.ChatState)
		}
	}
	svc.manager.Start = func(chat.Spec, string) (chat.Runner, error) {
		stream := make(chan chat.Event, 1)
		stream <- chat.Event{Kind: chat.KindText, Text: "hello"}
		close(stream)
		return chatTestRunner{events: stream}, nil
	}
	state, err := svc.New(root, "claude", "read", 0)
	if err != nil {
		t.Fatal(err)
	}
	id := state.Chat.ID
	if err := svc.Send(id, "say hello", ""); err != nil {
		t.Fatal(err)
	}
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	select {
	case e := <-events:
		if e.ID != id || e.Event.Kind != chat.KindText || e.Event.Text != "hello" {
			t.Fatalf("unexpected chat event: %+v", e)
		}
	case <-deadline.C:
		t.Fatal("timed out waiting for chat:event")
	}
	for {
		select {
		case state := <-states:
			if state.Running {
				continue // the update sent when the turn starts
			}
			if state.Chat == nil || state.Chat.ID != id ||
				len(state.Chat.Turns) != 1 || state.Chat.Turns[0].Reply != "hello" {
				t.Fatalf("unexpected final chat state: %+v", state)
			}
			return
		case <-deadline.C:
			t.Fatal("timed out waiting for the final chat:state")
		}
	}
}
