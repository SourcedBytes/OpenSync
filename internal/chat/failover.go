package chat

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"openrouting/internal/confidence"
	"openrouting/internal/runner"
)

// KindFailover reports a handoff: Text says who took over from whom, and why,
// or that an edit chat waits for the user to confirm one.
const KindFailover = "failover"

// Handoff records another account taking over a chat after a turn failed
// because the old one hit a limit or lost its sign-in.
type Handoff struct {
	Turn    int       `json:"turn"` // index of the failed turn
	From    string    `json:"from"`
	To      string    `json:"to"`
	Reason  string    `json:"reason"` // the failure class: quota, rate_limit, auth, provider_error
	Hit     string    `json:"hit"`    // the limit pattern that matched
	At      time.Time `json:"at"`
	Pending bool      `json:"pending,omitempty"` // an edit chat waiting for ConfirmFailover
	// Blocked says why an edit chat's failover needs confirmation.
	Blocked string `json:"blocked,omitempty"`
}

// handoffTurns and handoffBytes bound the local transcript the new account gets.
const (
	handoffTurns = 6
	handoffBytes = 6000
)

// failoverClass is the failure class of a failed turn when it is one another
// account can fix (a limit or a sign-in), and the matching pattern.
func failoverClass(turn *Turn, patterns []string) (string, string) {
	if turn.Outcome != confidence.Failed {
		return "", ""
	}
	blob := strings.ToLower(runner.StripANSI(turn.Error + "\n" + turn.Reply))
	for _, p := range patterns {
		if p != "" && strings.Contains(blob, strings.ToLower(p)) {
			return runner.ClassifyLimit(p), p
		}
	}
	return "", ""
}

// handoffNote is the context a new account starts from: the last turns of the
// chat, cut to size. It is built locally; no model is asked to summarize.
func handoffNote(c *Chat, from string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "You are taking over this chat from another session (%s), which stopped before answering the last message. Earlier turns, most recent last:\n", from)
	turns := c.Turns
	if len(turns) > 0 {
		turns = turns[:len(turns)-1] // the failed turn is resent as the prompt
	}
	if len(turns) > handoffTurns {
		turns = turns[len(turns)-handoffTurns:]
	}
	var parts []string
	for _, t := range turns {
		reply := strings.TrimSpace(t.Reply)
		if reply == "" {
			reply = "(no reply)"
		}
		parts = append(parts, "User: "+strings.TrimSpace(t.Prompt)+"\nAssistant: "+reply)
	}
	text := strings.Join(parts, "\n\n")
	if c.Seed != "" {
		text = "Summary of an even earlier chat:\n" + c.Seed + "\n\n" + text
	}
	if len(text) > handoffBytes {
		text = "[...]\n" + text[len(text)-handoffBytes:]
	}
	if strings.TrimSpace(text) == "" {
		text = "(this was the first message)"
	}
	return b.String() + "\n" + text
}

// maybeFailover runs after a failed turn. A read chat moves to the next
// account and resends the prompt. An edit chat does so only when the failed
// turn changed no files (its before and after snapshots match); otherwise the
// handoff waits for ConfirmFailover.
func (m *Manager) maybeFailover(c *Chat, target Target) {
	if m.Failover == nil || len(c.Turns) == 0 {
		return
	}
	idx := len(c.Turns) - 1
	turn := c.Turns[idx]
	class, hit := failoverClass(&turn, target.LimitPatterns)
	if class == "" {
		return
	}
	next := ""
	for _, a := range m.Failover(c.Project, c.Account) {
		if a != c.Account && !m.triedFor(c, idx, a) {
			next = a
			break
		}
	}
	if next == "" {
		m.emitFailover(c.ID, fmt.Sprintf("%s hit a limit (%s) and no other account is set to take over", c.Account, class))
		return
	}
	h := Handoff{Turn: idx, From: c.Account, To: next, Reason: class, Hit: hit, At: time.Now().UTC()}
	if c.Mode == "edit" {
		switch {
		case turn.Before == "" || turn.After == "":
			h.Blocked = "no snapshot of the files around the failed turn"
		case turn.Before != turn.After:
			h.Blocked = "the failed turn changed files"
		}
		if h.Blocked != "" {
			h.Pending = true
			m.mu.Lock()
			c.Handoffs = append(c.Handoffs, h)
			err := m.Store.Save(c)
			m.mu.Unlock()
			if err != nil {
				m.emitFailover(c.ID, "could not save the chat: "+err.Error())
			}
			m.emitFailover(c.ID, fmt.Sprintf("%s hit a limit (%s); %s, so %s takes over only when you confirm", c.Account, class, h.Blocked, next))
			m.changed(c)
			return
		}
	}
	if err := m.handOver(c.ID, h); err != nil {
		m.emitFailover(c.ID, "failover to "+next+" failed: "+err.Error())
	}
}

func (m *Manager) triedFor(c *Chat, turn int, account string) bool {
	for _, h := range c.Handoffs {
		if h.Turn >= turn-1 && h.From == account && !h.Pending {
			return true
		}
	}
	return false
}

func (m *Manager) emitFailover(id, text string) {
	if m.OnEvent != nil {
		m.OnEvent(id, Event{Kind: KindFailover, Text: text})
	}
}

func (m *Manager) changed(c *Chat) {
	if m.OnChange != nil {
		m.mu.Lock()
		s := snapshotChat(c)
		m.mu.Unlock()
		m.OnChange(s)
	}
}

// handOver switches the chat to h.To and resends the failed turn's prompt
// with the handoff note.
func (m *Manager) handOver(id string, h Handoff) error {
	m.mu.Lock()
	c, err := m.Store.Load(id)
	if err != nil {
		m.mu.Unlock()
		return err
	}
	target, err := m.Resolve(c.Project, h.To)
	if err != nil {
		m.mu.Unlock()
		return err
	}
	prompt := c.Turns[h.Turn].Prompt
	note := handoffNote(c, c.Account)
	if target.CLI != c.Backend {
		c.Model = ""
		if tiers := m.settings(c.Project).Tiers[target.CLI]; len(tiers) > 0 {
			c.Model = tiers[0].Model
		}
	}
	c.Account, c.Backend, c.SessionID = h.To, target.CLI, ""
	c.Handoff = note
	h.Pending, h.Blocked = false, ""
	c.Handoffs = append(c.Handoffs, h)
	err = m.Store.Save(c)
	m.mu.Unlock()
	if err != nil {
		return err
	}
	m.emitFailover(id, fmt.Sprintf("%s took over from %s (%s)", h.To, h.From, h.Reason))
	return m.Send(id, prompt, "")
}

// ConfirmFailover lets a waiting edit chat hand over. It refuses when the
// project's files changed since the failed turn ended, since the new account
// would start from files nobody has looked at.
func (m *Manager) ConfirmFailover(id string) error {
	m.mu.Lock()
	if m.live[id] != nil {
		m.mu.Unlock()
		return errors.New("turn already running")
	}
	c, err := m.Store.Load(id)
	m.mu.Unlock()
	if err != nil {
		return err
	}
	n := len(c.Handoffs)
	if n == 0 || !c.Handoffs[n-1].Pending {
		return errors.New("no failover is waiting for confirmation")
	}
	h := c.Handoffs[n-1]
	turn := c.Turns[h.Turn]
	if turn.After != "" && m.Snapshot != nil {
		if now := m.Snapshot(c.Project); now != turn.After {
			return errors.New("the project's files changed after the failed turn; review them and send the message again yourself")
		}
	}
	m.mu.Lock()
	c.Handoffs = c.Handoffs[:n-1]
	err = m.Store.Save(c)
	m.mu.Unlock()
	if err != nil {
		return err
	}
	return m.handOver(id, h)
}
