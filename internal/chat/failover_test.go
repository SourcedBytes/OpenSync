package chat

import (
	"strings"
	"sync"
	"testing"
	"time"

	"openrouting/internal/confidence"
)

type failoverRig struct {
	m        *Manager
	mu       sync.Mutex
	specs    []Spec
	prompts  []string
	replies  map[string][]Event // account -> events of its turns
	events   []Event
	snapshot string
	done     chan struct{}
}

func newFailoverRig(t *testing.T, accounts map[string]string, order []string) *failoverRig {
	r := &failoverRig{replies: map[string][]Event{}, done: make(chan struct{}, 10), snapshot: "tree1"}
	r.m = &Manager{
		Store: Store{Dir: t.TempDir()},
		Resolve: func(project, account string) (Target, error) {
			return Target{CLI: accounts[account], Bin: "/bin/" + account, LimitPatterns: []string{"usage limit", "Failed to authenticate"}}, nil
		},
		Failover: func(project, account string) []string { return order },
		Start: func(s Spec, prompt string) (Runner, error) {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.specs = append(r.specs, s)
			r.prompts = append(r.prompts, prompt)
			account := strings.TrimPrefix(s.Bin, "/bin/")
			return newFakeManagerRunner(r.replies[account], true), nil
		},
		Snapshot: func(string) string { r.mu.Lock(); defer r.mu.Unlock(); return r.snapshot },
		OnEvent: func(id string, e Event) {
			r.mu.Lock()
			r.events = append(r.events, e)
			r.mu.Unlock()
		},
		OnChange: func(c *Chat) {
			if t := c.Turns[len(c.Turns)-1]; !t.Ended.IsZero() {
				r.done <- struct{}{}
			}
		},
	}
	return r
}

// wait blocks until the chat has turns finished turns. It reads the store
// only after a turn ends: on Windows a read racing Save's rename fails it.
func (r *failoverRig) wait(t *testing.T, id string, turns int) *Chat {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case <-r.done:
		case <-deadline:
			t.Fatalf("chat did not reach %d finished turns", turns)
		}
		time.Sleep(20 * time.Millisecond) // let a failover start its turn
		if len(r.m.Running()) > 0 {
			continue
		}
		c, err := r.m.Store.Load(id)
		if err == nil && len(c.Turns) >= turns && !c.Turns[turns-1].Ended.IsZero() {
			return c
		}
	}
}

func (r *failoverRig) failoverTexts() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, e := range r.events {
		if e.Kind == KindFailover {
			out = append(out, e.Text)
		}
	}
	return out
}

var limitHit = []Event{{Kind: KindError, Error: "You've hit your usage limit. Try again in 3 hours."}}
var answer = []Event{{Kind: KindText, Text: "the answer"}, {Kind: KindDone}}

func TestReadChatFailsOver(t *testing.T) {
	r := newFailoverRig(t, map[string]string{"claude": "claude", "codex": "codex"}, []string{"claude", "codex"})
	r.replies["claude"] = answer
	c, err := r.m.New("/proj", "claude", "read", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.m.Send(c.ID, "first question", ""); err != nil {
		t.Fatal(err)
	}
	r.wait(t, c.ID, 1)
	r.replies["claude"] = limitHit
	r.replies["codex"] = answer
	if err := r.m.Send(c.ID, "second question", ""); err != nil {
		t.Fatal(err)
	}
	c = r.wait(t, c.ID, 3)
	if c.Account != "codex" || c.Backend != "codex" || len(c.Handoffs) != 1 || c.Handoff != "" {
		t.Fatalf("%+v", c)
	}
	h := c.Handoffs[0]
	if h.From != "claude" || h.To != "codex" || h.Reason != "quota" || h.Turn != 1 || h.Pending {
		t.Fatalf("%+v", h)
	}
	if c.Turns[1].Outcome != confidence.Failed || c.Turns[2].Outcome != confidence.Completed || c.Turns[2].Prompt != "second question" {
		t.Fatalf("%+v", c.Turns)
	}
	// The new account starts a fresh session with the local transcript.
	last := r.prompts[len(r.prompts)-1]
	if r.specs[len(r.specs)-1].Resume || !strings.Contains(last, "taking over this chat from another session (claude)") ||
		!strings.Contains(last, "User: first question\nAssistant: the answer") || !strings.HasSuffix(last, "The message to answer now:\nsecond question") ||
		strings.Contains(last, "usage limit") {
		t.Fatal(last)
	}
	if texts := r.failoverTexts(); len(texts) != 1 || texts[0] != "codex took over from claude (quota)" {
		t.Fatal(texts)
	}
}

func TestFailoverStopsWhenEveryAccountFails(t *testing.T) {
	r := newFailoverRig(t, map[string]string{"a": "claude", "b": "claude"}, []string{"a", "b"})
	r.replies["a"], r.replies["b"] = limitHit, limitHit
	c, _ := r.m.New("/proj", "a", "read", 0)
	r.m.Send(c.ID, "q", "")
	c = r.wait(t, c.ID, 2)
	time.Sleep(50 * time.Millisecond)
	c, _ = r.m.Store.Load(c.ID)
	if len(c.Turns) != 2 || len(c.Handoffs) != 1 || c.Account != "b" {
		t.Fatalf("%+v", c)
	}
	texts := r.failoverTexts()
	if len(texts) != 2 || !strings.Contains(texts[1], "no other account is set to take over") {
		t.Fatal(texts)
	}
}

func TestEditChatFailover(t *testing.T) {
	r := newFailoverRig(t, map[string]string{"a": "claude", "b": "codex"}, []string{"b"})
	r.replies["a"] = limitHit
	r.replies["b"] = answer
	// The failed turn changed no files: the handoff is automatic.
	c, _ := r.m.New("/proj", "a", "edit", 0)
	r.m.Send(c.ID, "q", "")
	c = r.wait(t, c.ID, 2)
	if c.Account != "b" || c.Handoffs[0].Pending {
		t.Fatalf("%+v", c)
	}

	// The failed turn changed files: it waits for confirmation.
	c, _ = r.m.New("/proj", "a", "edit", 0)
	r.m.Start = func(s Spec, prompt string) (Runner, error) {
		r.mu.Lock()
		r.snapshot = "tree2" // the agent edited a file before it failed
		r.mu.Unlock()
		return newFakeManagerRunner(limitHit, true), nil
	}
	r.m.Send(c.ID, "q", "")
	c = r.wait(t, c.ID, 1)
	time.Sleep(50 * time.Millisecond)
	c, _ = r.m.Store.Load(c.ID)
	if c.Account != "a" || len(c.Handoffs) != 1 || !c.Handoffs[0].Pending || c.Handoffs[0].Blocked != "the failed turn changed files" {
		t.Fatalf("%+v", c)
	}
	// Files changed again since the failure: refuse.
	r.mu.Lock()
	r.snapshot = "tree3"
	r.mu.Unlock()
	if err := r.m.ConfirmFailover(c.ID); err == nil || !strings.Contains(err.Error(), "files changed after the failed turn") {
		t.Fatal(err)
	}
	// Back to the state the failure left: confirming hands over.
	r.mu.Lock()
	r.snapshot = "tree2"
	r.mu.Unlock()
	r.m.Start = func(s Spec, prompt string) (Runner, error) { return newFakeManagerRunner(answer, true), nil }
	if err := r.m.ConfirmFailover(c.ID); err != nil {
		t.Fatal(err)
	}
	c = r.wait(t, c.ID, 2)
	if c.Account != "b" || len(c.Handoffs) != 1 || c.Handoffs[0].Pending || c.Turns[1].Outcome != confidence.Completed {
		t.Fatalf("%+v", c)
	}
	if err := r.m.ConfirmFailover(c.ID); err == nil {
		t.Fatal("nothing should be waiting")
	}
}

func TestNoFailoverWithoutLimit(t *testing.T) {
	r := newFailoverRig(t, map[string]string{"a": "claude", "b": "claude"}, []string{"b"})
	r.replies["a"] = []Event{{Kind: KindError, Error: "syntax error in tool call"}}
	c, _ := r.m.New("/proj", "a", "read", 0)
	r.m.Send(c.ID, "q", "")
	c = r.wait(t, c.ID, 1)
	time.Sleep(50 * time.Millisecond)
	c, _ = r.m.Store.Load(c.ID)
	if c.Account != "a" || len(c.Handoffs) != 0 || len(c.Turns) != 1 {
		t.Fatalf("%+v", c)
	}
}
