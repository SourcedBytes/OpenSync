package chat

import (
	"crypto/rand"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"openrouting/internal/confidence"
)

type Target struct {
	CLI  string // "claude" or "codex"
	Bin  string
	Env  []string
	Home string // Expanded CODEX_HOME or CLAUDE_CONFIG_DIR, if set.
	// LimitPatterns are the account's limit_patterns: text that means the
	// account hit a limit or lost its sign-in, so another may take over.
	LimitPatterns []string
}

type Runner interface {
	Events() <-chan Event
	Steer(string) error
	Stop()
	Stopped() bool
}

type Manager struct {
	Store    Store
	Settings func(project string) Settings
	Resolve  func(project, account string) (Target, error)
	Start    func(Spec, string) (Runner, error)
	OnEvent  func(chatID string, e Event)
	OnChange func(c *Chat)
	// Snapshot records the project's files and returns an id for them, or ""
	// when it cannot (for example outside a git repository). Chats that can
	// edit files take one before and after each turn.
	Snapshot func(dir string) string
	// Failover lists, in order, the accounts that may take over a chat of the
	// given account when a turn fails on a limit; nil turns failover off.
	Failover func(project, account string) []string

	mu   sync.Mutex
	live map[string]*liveTurn
}

type liveTurn struct {
	chat      *Chat
	runner    Runner
	target    Target
	steered   bool
	redirect  string
	summarize bool
}

type ChatState struct {
	Chat        *Chat
	Score       confidence.Score
	Tiers       []TierState
	Used        int64
	BudgetState string
	Running     bool
}

type TierState struct {
	Tier     confidence.Tier
	Unlocked bool
	Reason   string
}

func (m *Manager) settings(project string) Settings {
	if m.Settings == nil {
		return SettingsFrom(nil)
	}
	return m.Settings(project)
}

func (m *Manager) New(project, account, mode string, budget int64) (*Chat, error) {
	target, err := m.Resolve(project, account)
	if err != nil {
		return nil, err
	}
	s := m.settings(project)
	if budget <= 0 {
		budget = s.Budget
	}
	c := &Chat{
		ID: NewID(), Project: project, Account: account, Backend: target.CLI,
		Mode: mode, Budget: budget, ContextWindow: s.ContextWindow,
	}
	if tiers := s.Tiers[c.Backend]; len(tiers) > 0 {
		c.Model = tiers[0].Model
	}
	if err := m.Store.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

func (m *Manager) State(id string) (ChatState, error) {
	m.mu.Lock()
	live := m.live[id]
	var c *Chat
	var err error
	if live != nil {
		c = snapshotChat(live.chat)
	} else {
		c, err = m.Store.Load(id)
	}
	m.mu.Unlock()
	if err != nil {
		return ChatState{}, err
	}
	s := ChatState{Chat: c, Score: c.Score(), Used: c.Used(), BudgetState: c.BudgetState(), Running: live != nil}
	tiers := m.settings(c.Project).Tiers[c.Backend]
	for _, tier := range tiers {
		unlocked, reason := confidence.Allowed(tiers, tier.Model, s.Score)
		s.Tiers = append(s.Tiers, TierState{Tier: tier, Unlocked: unlocked, Reason: reason})
	}
	return s, nil
}

func snapshotChat(c *Chat) *Chat {
	snapshot := *c
	snapshot.Turns = slices.Clone(c.Turns)
	for i := range snapshot.Turns {
		turn := &snapshot.Turns[i]
		turn.Tools = slices.Clone(turn.Tools)
		turn.Steers = slices.Clone(turn.Steers)
		turn.Reviews = maps.Clone(turn.Reviews)
	}
	return &snapshot
}

func (m *Manager) Running() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	ids := make([]string, 0, len(m.live))
	for id := range m.live {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

func (m *Manager) Send(id, prompt, model string) error {
	return m.send(id, prompt, model, false)
}

func (m *Manager) FreshFromSummary(id string) error {
	return m.send(id, "Summarize this conversation so a new session can continue it: the goal, decisions made, files touched, and open items. Under 300 words. Reply with the summary only.", "", true)
}

func (m *Manager) send(id, prompt, model string, summarize bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.live[id] != nil {
		return errors.New("turn already running")
	}
	if strings.TrimSpace(prompt) == "" {
		return errors.New("empty prompt")
	}
	c, err := m.Store.Load(id)
	if err != nil {
		return err
	}
	if summarize && len(c.Turns) == 0 {
		return errors.New("chat has no turns")
	}
	if c.BudgetState() == "over" {
		return errors.New("token budget used up; raise it or start fresh")
	}
	if model == "" {
		model = c.Model
	}
	tiers := m.settings(c.Project).Tiers[c.Backend]
	if summarize && len(tiers) > 0 {
		model = tiers[0].Model
	}
	if ok, reason := confidence.Allowed(tiers, model, c.Score()); !ok {
		return errors.New(reason)
	}
	target, err := m.Resolve(c.Project, c.Account)
	if err != nil {
		return err
	}
	spec := Spec{
		Backend: c.Backend, Bin: target.Bin, Env: target.Env, Dir: c.Project,
		Model: model, Mode: c.Mode, SessionID: c.SessionID, Resume: c.SessionID != "",
		BudgetLeft: c.Budget - c.Used(),
	}
	if c.Backend == "claude" && !spec.Resume {
		var uuid [16]byte
		rand.Read(uuid[:])
		uuid[6] = uuid[6]&0x0f | 0x40
		uuid[8] = uuid[8]&0x3f | 0x80
		spec.SessionID = fmt.Sprintf("%x-%x-%x-%x-%x", uuid[:4], uuid[4:6], uuid[6:8], uuid[8:10], uuid[10:])
		c.SessionID = spec.SessionID
	}
	runnerPrompt := prompt
	if c.Seed != "" && len(c.Turns) == 0 {
		runnerPrompt = "Summary of an earlier chat, for context:\n" + c.Seed + "\n\n" + prompt
	}
	if c.Handoff != "" {
		runnerPrompt = c.Handoff + "\n\nThe message to answer now:\n" + prompt
		c.Handoff = ""
	}
	var before string
	if c.Mode == "edit" && m.Snapshot != nil {
		before = m.Snapshot(c.Project)
	}
	c.Turns = append(c.Turns, Turn{Prompt: prompt, Model: model, Started: time.Now().UTC(), Before: before})
	c.Model = model
	if err := m.Store.Save(c); err != nil {
		return err
	}
	var runner Runner
	if m.Start == nil {
		runner, err = StartTurn(spec, runnerPrompt)
	} else {
		runner, err = m.Start(spec, runnerPrompt)
	}
	if err != nil {
		if !spec.Resume {
			c.SessionID = ""
		}
		turn := &c.Turns[len(c.Turns)-1]
		turn.Error, turn.Outcome, turn.Ended = err.Error(), confidence.Failed, time.Now().UTC()
		return errors.Join(err, m.Store.Save(c))
	}
	if m.live == nil {
		m.live = make(map[string]*liveTurn)
	}
	live := &liveTurn{chat: c, target: target, runner: runner, summarize: summarize}
	m.live[id] = live
	go m.fold(live)
	return nil
}

func (m *Manager) fold(live *liveTurn) {
	c, target, runner := live.chat, live.target, live.runner
	turn := &c.Turns[len(c.Turns)-1]
	if m.OnChange != nil {
		// Show the new turn right away; some CLIs print nothing for a while.
		m.mu.Lock()
		snapshot := snapshotChat(c)
		m.mu.Unlock()
		m.OnChange(snapshot)
	}
	for e := range runner.Events() {
		m.mu.Lock()
		switch e.Kind {
		case KindText:
			turn.Reply += e.Text
		case KindTool:
			turn.Tools = append(turn.Tools, e.Tool)
		case KindSession:
			if e.SessionID != "" {
				c.SessionID = e.SessionID
			}
		case KindUsage:
			turn.Usage.Input += e.Usage.Input
			turn.Usage.CacheWrite += e.Usage.CacheWrite
			turn.Usage.CacheRead += e.Usage.CacheRead
			turn.Usage.Output += e.Usage.Output
			turn.ContextTokens = e.Usage.ContextTokens()
		case KindDone:
			if e.ContextWindow > 0 {
				c.ContextWindow = e.ContextWindow
			}
		case KindError:
			turn.Error = e.Error
		}
		var snapshot *Chat
		if m.OnChange != nil && (e.Kind == KindUsage || e.Kind == KindDone || e.Kind == KindError) {
			snapshot = snapshotChat(c)
		}
		m.mu.Unlock()
		if m.OnEvent != nil {
			m.OnEvent(c.ID, e)
		}
		if snapshot != nil {
			m.OnChange(snapshot)
		}
	}
	var after string
	if turn.Before != "" && m.Snapshot != nil {
		after = m.Snapshot(c.Project)
	}
	m.mu.Lock()
	if m.live[c.ID] != live {
		m.mu.Unlock()
		return // Delete removed the chat while the runner was winding down.
	}
	turn.After = after
	if c.Backend == "codex" && target.Home != "" {
		if window, _ := CodexSessionInfo(target.Home, c.SessionID); window > 0 {
			c.ContextWindow = window
		}
	}
	switch {
	case live.redirect != "":
		turn.Outcome = confidence.Steered
	case runner.Stopped() && turn.Error != "token budget reached":
		turn.Outcome = confidence.Stopped
	case turn.Error != "":
		turn.Outcome = confidence.Failed
	case live.steered:
		turn.Outcome = confidence.Steered
	default:
		turn.Outcome = confidence.Completed
	}
	turn.Ended = time.Now().UTC()
	err := m.Store.Save(c)
	delete(m.live, c.ID)
	m.mu.Unlock()
	if err != nil && m.OnEvent != nil {
		m.OnEvent(c.ID, Event{Kind: KindError, Error: fmt.Sprintf("save chat: %v", err)})
	}
	if m.OnChange != nil {
		m.OnChange(snapshotChat(c))
	}
	if live.redirect != "" {
		if err := m.Send(c.ID, "Change of direction from the user: "+live.redirect, c.Model); err != nil && m.OnEvent != nil {
			m.OnEvent(c.ID, Event{Kind: KindError, Error: err.Error()})
		}
	}
	if turn.Outcome == confidence.Failed && live.redirect == "" && !live.summarize {
		m.maybeFailover(c, target)
	}
	if live.summarize {
		if err := m.fresh(c, turn); err != nil && m.OnEvent != nil {
			m.OnEvent(c.ID, Event{Kind: KindError, Error: "summary failed: " + err.Error()})
		}
	}
}

func (m *Manager) fresh(old *Chat, turn *Turn) error {
	if turn.Error != "" {
		return errors.New(turn.Error)
	}
	if turn.Reply == "" {
		return errors.New("empty reply")
	}
	c, err := m.New(old.Project, old.Account, old.Mode, old.Budget)
	if err != nil {
		return err
	}
	c.Seed, c.SeededFrom = turn.Reply, old.ID
	title := []rune("Fresh: " + old.Title)
	c.Title = string(title[:min(60, len(title))])
	if err := m.Store.Save(c); err != nil {
		return err
	}
	if m.OnEvent != nil {
		m.OnEvent(old.ID, Event{Kind: KindFresh, Text: c.ID})
	}
	if m.OnChange != nil {
		m.OnChange(c)
	}
	return nil
}

func (m *Manager) Steer(id, text string) error {
	m.mu.Lock()
	live := m.live[id]
	if live == nil {
		m.mu.Unlock()
		return errors.New("no turn running")
	}
	if strings.TrimSpace(text) == "" {
		m.mu.Unlock()
		return errors.New("empty steer")
	}
	turn := &live.chat.Turns[len(live.chat.Turns)-1]
	turn.Steers = append(turn.Steers, text)
	live.steered = true
	err := live.runner.Steer(text)
	redirect := errors.Is(err, ErrCannotSteer)
	if redirect {
		live.redirect = text
	}
	snapshot := snapshotChat(live.chat)
	m.mu.Unlock()
	if m.OnChange != nil {
		m.OnChange(snapshot)
	}
	if redirect {
		live.runner.Stop()
		return nil
	}
	return err
}

func (m *Manager) SetBudget(id string, budget int64) error {
	if budget <= 0 {
		return errors.New("token budget must be positive")
	}
	m.mu.Lock()
	var c *Chat
	var err error
	if live := m.live[id]; live != nil {
		live.chat.Budget = budget
		c = snapshotChat(live.chat)
	} else if c, err = m.Store.Load(id); err == nil {
		c.Budget = budget
		err = m.Store.Save(c)
	}
	m.mu.Unlock()
	if err == nil && m.OnChange != nil {
		m.OnChange(c)
	}
	return err
}

// SetModel selects an unlocked model for the chat's next turn.
func (m *Manager) SetModel(id, model string) error {
	m.mu.Lock()
	var c *Chat
	var err error
	if live := m.live[id]; live != nil {
		c = live.chat
	} else if c, err = m.Store.Load(id); err != nil {
		m.mu.Unlock()
		return err
	}
	tiers := m.settings(c.Project).Tiers[c.Backend]
	if !slices.ContainsFunc(tiers, func(tier confidence.Tier) bool { return tier.Model == model }) {
		m.mu.Unlock()
		return fmt.Errorf("unknown model %q", model)
	}
	if ok, reason := confidence.Allowed(tiers, model, c.Score()); !ok {
		m.mu.Unlock()
		return errors.New(reason)
	}
	previous := c.Model
	c.Model = model
	var snapshot *Chat
	if err = m.Store.Save(c); err != nil {
		c.Model = previous
	} else if m.OnChange != nil {
		snapshot = snapshotChat(c)
	}
	m.mu.Unlock()
	if snapshot != nil {
		m.OnChange(snapshot)
	}
	return err
}

func (m *Manager) Stop(id string) error {
	m.mu.Lock()
	live := m.live[id]
	m.mu.Unlock()
	if live == nil {
		return errors.New("no turn running")
	}
	live.runner.Stop()
	return nil
}

func (m *Manager) List() ([]*Chat, error) { return m.Store.List() }

// SetReview records the user's decision on one file a turn changed. Undoing a
// change on disk is the caller's job; this only remembers the decision.
func (m *Manager) SetReview(id string, turn int, path, decision string) error {
	if decision != "accepted" && decision != "rejected" {
		return fmt.Errorf("unknown review decision %q", decision)
	}
	m.mu.Lock()
	if m.live[id] != nil {
		m.mu.Unlock()
		return errors.New("wait until the turn finishes")
	}
	c, err := m.Store.Load(id)
	if err == nil && (turn < 0 || turn >= len(c.Turns)) {
		err = errors.New("no such turn")
	}
	if err == nil {
		t := &c.Turns[turn]
		if t.Reviews == nil {
			t.Reviews = map[string]string{}
		}
		t.Reviews[path] = decision
		err = m.Store.Save(c)
	}
	m.mu.Unlock()
	if err == nil && m.OnChange != nil {
		m.OnChange(snapshotChat(c))
	}
	return err
}

func (m *Manager) Delete(id string) error {
	m.mu.Lock()
	err := m.Store.Delete(id)
	live := m.live[id]
	if err == nil {
		delete(m.live, id)
	}
	m.mu.Unlock()
	if live != nil {
		live.runner.Stop()
	}
	return err
}

// Recover marks turns left running by an earlier app session as stopped, so they
// do not show as running forever. Call it once at startup.
func (m *Manager) Recover() error {
	chats, err := m.Store.List()
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	var errs []error
	for _, c := range chats {
		if m.live[c.ID] != nil || len(c.Turns) == 0 {
			continue
		}
		turn := &c.Turns[len(c.Turns)-1]
		if turn.Outcome != "" {
			continue
		}
		turn.Outcome = confidence.Stopped
		if turn.Error == "" {
			turn.Error = "the app closed during this turn"
		}
		if turn.Ended.IsZero() {
			turn.Ended = time.Now().UTC()
		}
		errs = append(errs, m.Store.Save(c))
	}
	return errors.Join(errs...)
}
