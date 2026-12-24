package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"openrouting/internal/accounts"
	"openrouting/internal/chat"
	"openrouting/internal/confidence"
	"openrouting/internal/config"
	"openrouting/internal/ojson"

	"github.com/wailsapp/wails/v3/pkg/application"
)

type ChatEvent struct {
	ID    string
	Event chat.Event
}

type ChatAccount struct {
	Name, CLI, Location string
	Tiers               []confidence.Tier
}

type ChatSummary struct {
	ID, Title, Project, Account, Backend, Model string
	Updated                                     time.Time
	Used, Budget                                int64
	Score                                       int
	Running                                     bool
	Turns                                       int
}

type ChatService struct {
	manager *chat.Manager
	emit    func(name string, data any)
}

func init() {
	application.RegisterEvent[ChatEvent]("chat:event")
	application.RegisterEvent[chat.ChatState]("chat:state")
}

func NewChatService() *ChatService {
	s := &ChatService{
		emit: func(name string, data any) { application.Get().Event.Emit(name, data) },
	}
	s.manager = &chat.Manager{
		Store: chat.Store{Dir: filepath.Join(config.Home(), "chats")},
		Settings: func(project string) chat.Settings {
			cfg, err := loadRunConfig(project)
			if err != nil {
				cfg = ojson.NewObject()
			}
			return chat.SettingsFrom(cfg)
		},
		Resolve: resolveChatTarget,
		Failover: func(project, account string) []string {
			cfg, err := loadRunConfig(project)
			if err != nil {
				return nil
			}
			return chat.FailoverAccounts(cfg, account)
		},
		Snapshot: func(dir string) string {
			tree, _ := takeSnapshot(dir) // Without a snapshot the turn just has no review.
			return tree
		},
		OnEvent: func(id string, e chat.Event) {
			s.emit("chat:event", ChatEvent{ID: id, Event: e})
		},
		OnChange: func(c *chat.Chat) {
			state, err := s.manager.State(c.ID)
			if err != nil {
				state = chat.ChatState{Chat: c, Score: c.Score(), Used: c.Used(), BudgetState: c.BudgetState()}
			}
			s.emit("chat:state", state)
		},
	}
	_ = s.manager.Recover() // best effort: a broken chat file only keeps its stale state
	return s
}

func resolveChatTarget(project, account string) (chat.Target, error) {
	cfg, err := loadRunConfig(project)
	if err != nil {
		return chat.Target{}, err
	}
	return chat.ResolveTarget(cfg, account)
}

func (s *ChatService) Accounts(root string) ([]ChatAccount, error) {
	cfg, err := loadRunConfig(root)
	if err != nil {
		return nil, err
	}
	settings := chat.SettingsFrom(cfg)
	result := []ChatAccount{}
	for _, a := range accounts.List(cfg) {
		if chat.SupportsChat(a.CLI) {
			result = append(result, ChatAccount{
				Name: a.Name, CLI: a.CLI.Name, Location: a.Location(), Tiers: settings.Tiers[a.CLI.Name],
			})
		}
	}
	return result, nil
}

func (s *ChatService) New(root, account, mode string, budget int64) (chat.ChatState, error) {
	if mode != "read" && mode != "edit" {
		return chat.ChatState{}, errors.New("chat mode must be read or edit")
	}
	c, err := s.manager.New(root, account, mode, budget)
	if err != nil {
		return chat.ChatState{}, err
	}
	return s.manager.State(c.ID)
}

func (s *ChatService) List(root string) ([]ChatSummary, error) {
	chats, err := s.manager.List()
	if err != nil {
		return nil, err
	}
	running := make(map[string]bool)
	for _, id := range s.manager.Running() {
		running[id] = true
	}
	result := []ChatSummary{}
	for _, c := range chats {
		if root != "" && c.Project != root {
			continue
		}
		result = append(result, ChatSummary{
			ID: c.ID, Title: c.Title, Project: c.Project, Account: c.Account, Backend: c.Backend, Model: c.Model,
			Updated: c.Updated, Used: c.Used(), Budget: c.Budget, Score: c.Score().Value, Running: running[c.ID], Turns: len(c.Turns),
		})
	}
	return result, nil
}

func (s *ChatService) State(id string) (chat.ChatState, error) { return s.manager.State(id) }

func (s *ChatService) SetModel(id, model string) error { return s.manager.SetModel(id, model) }

func (s *ChatService) Suggest(id string) (chat.Suggestion, error) {
	state, err := s.State(id)
	if err != nil {
		return chat.Suggestion{}, err
	}
	return chat.Suggest(state.Chat, state.Tiers), nil
}

func (s *ChatService) Send(id, prompt, model string) error { return s.manager.Send(id, prompt, model) }

func (s *ChatService) Steer(id, text string) error { return s.manager.Steer(id, text) }

func (s *ChatService) Stop(id string) error { return s.manager.Stop(id) }

func (s *ChatService) SetBudget(id string, budget int64) error {
	return s.manager.SetBudget(id, budget)
}

func (s *ChatService) Fresh(id string) error { return s.manager.FreshFromSummary(id) }

// ConfirmFailover lets the next account take over an edit chat whose failed
// turn changed files, once the user has looked at them.
func (s *ChatService) ConfirmFailover(id string) error { return s.manager.ConfirmFailover(id) }

func (s *ChatService) Delete(id string) error { return s.manager.Delete(id) }

func (s *ChatService) ServiceShutdown() error {
	for _, id := range s.manager.Running() {
		_ = s.manager.Stop(id) // A turn may already have finished.
	}
	return nil
}

// reviewTurn finds a finished turn that has snapshots to review.
func (s *ChatService) reviewTurn(id string, turn int) (chat.ChatState, *chat.Turn, error) {
	state, err := s.manager.State(id)
	if err != nil {
		return state, nil, err
	}
	if state.Chat == nil || turn < 0 || turn >= len(state.Chat.Turns) {
		return state, nil, errors.New("no such turn")
	}
	t := &state.Chat.Turns[turn]
	if t.Before == "" || t.After == "" {
		return state, nil, errors.New("this turn has no snapshot to review")
	}
	return state, t, nil
}

// TurnChanges lists the files one turn changed, with the user's decision on each.
func (s *ChatService) TurnChanges(id string, turn int) ([]TurnChange, error) {
	state, t, err := s.reviewTurn(id, turn)
	if err != nil {
		return nil, err
	}
	changes, err := turnChanges(state.Chat.Project, t.Before, t.After)
	for i := range changes {
		changes[i].Review = t.Reviews[changes[i].Path]
	}
	return changes, err
}

// TurnDiff is the change one turn made to one file.
func (s *ChatService) TurnDiff(id string, turn int, path string) (FileDiff, error) {
	state, t, err := s.reviewTurn(id, turn)
	if err != nil {
		return FileDiff{Lines: []DiffLine{}}, err
	}
	return turnDiff(state.Chat.Project, t.Before, t.After, path)
}

// Review accepts a turn's change to a file, which keeps it, or rejects it,
// which restores the file as it was before the turn.
func (s *ChatService) Review(id string, turn int, path string, accept bool) error {
	state, t, err := s.reviewTurn(id, turn)
	if err != nil {
		return err
	}
	if state.Running {
		return errors.New("wait until the turn finishes")
	}
	if t.Reviews[path] != "" {
		return fmt.Errorf("already %s", t.Reviews[path])
	}
	if accept {
		return s.manager.SetReview(id, turn, path, "accepted")
	}
	if err := rejectFile(state.Chat.Project, t.Before, t.After, path); err != nil {
		return err
	}
	return s.manager.SetReview(id, turn, path, "rejected")
}
