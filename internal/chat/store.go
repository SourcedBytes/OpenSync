package chat

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"openrouting/internal/confidence"
)

type Turn struct {
	Prompt        string             `json:"prompt"`
	Steers        []string           `json:"steers"`
	Reply         string             `json:"reply"`
	Tools         []string           `json:"tools"`
	Model         string             `json:"model"`
	Usage         Usage              `json:"usage"`
	ContextTokens int64              `json:"context_tokens"`
	Outcome       confidence.Outcome `json:"outcome"`
	Error         string             `json:"error"`
	Started       time.Time          `json:"started"`
	Ended         time.Time          `json:"ended"`
	// Before and After name snapshots of the project (git trees) taken around
	// a turn of a chat that can edit files, so its changes can be reviewed.
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
	// Reviews maps a changed path to "accepted" or "rejected".
	Reviews map[string]string `json:"reviews,omitempty"`
}

type Chat struct {
	ID            string    `json:"id"`
	Title         string    `json:"title"`
	Project       string    `json:"project"`
	Account       string    `json:"account"`
	Backend       string    `json:"backend"`
	Mode          string    `json:"mode"`
	Model         string    `json:"model"`
	SessionID     string    `json:"session_id"`
	Budget        int64     `json:"budget"`
	ContextWindow int64     `json:"context_window"`
	Turns         []Turn    `json:"turns"`
	Seed          string    `json:"seed,omitempty"`
	// Handoff is context for the next turn after another account took over;
	// it is sent once, with that turn's prompt.
	Handoff  string    `json:"handoff,omitempty"`
	Handoffs []Handoff `json:"handoffs,omitempty"`
	SeededFrom    string    `json:"seeded_from"`
	Created       time.Time `json:"created"`
	Updated       time.Time `json:"updated"`
}

func NewID() string {
	var b [8]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func (c *Chat) Used() int64 {
	var total int64
	for _, turn := range c.Turns {
		total += turn.Usage.Total()
	}
	return total
}

func (c *Chat) Score() confidence.Score {
	// The newest turn that has reported tokens: a turn that just started has none yet.
	var contextTokens int64
	for i := len(c.Turns) - 1; i >= 0; i-- {
		if c.Turns[i].ContextTokens > 0 {
			contextTokens = c.Turns[i].ContextTokens
			break
		}
	}
	var outcomes []confidence.Outcome
	for _, turn := range c.Turns {
		if turn.Outcome != "" {
			outcomes = append(outcomes, turn.Outcome)
		}
	}
	return confidence.Compute(contextTokens, c.ContextWindow, outcomes)
}

func (c *Chat) BudgetState() string {
	if c.Budget <= 0 {
		return ""
	}
	used := c.Used()
	if used >= c.Budget {
		return "over"
	}
	// Subtracting the rounded-down fifth gives ceil(80%) without overflow.
	if used >= c.Budget-c.Budget/5 {
		return "warn"
	}
	return ""
}

type Store struct{ Dir string }

func (s Store) path(id string) (string, error) {
	if id == "" || strings.ContainsAny(id, `/\`) || strings.Contains(id, "..") {
		return "", fmt.Errorf("invalid chat ID %q: %w", id, os.ErrInvalid)
	}
	return filepath.Join(s.Dir, id+".json"), nil
}

func (s Store) Save(c *Chat) error {
	path, err := s.path(c.ID)
	if err != nil {
		return err
	}
	c.Updated = time.Now().UTC()
	if c.Created.IsZero() {
		c.Created = c.Updated
	}
	if c.Title == "" && len(c.Turns) > 0 {
		line := c.Turns[0].Prompt
		if i := strings.IndexAny(line, "\r\n"); i >= 0 {
			line = line[:i]
		}
		runes := []rune(line)
		c.Title = string(runes[:min(60, len(runes))])
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(s.Dir, ".chat-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	writeErr := json.NewEncoder(f).Encode(c)
	closeErr := f.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func (s Store) Load(id string) (*Chat, error) {
	path, err := s.path(id)
	if err != nil {
		return nil, err
	}
	return readChat(path)
}

func readChat(path string) (*Chat, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var c *Chat
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, err
	}
	if c == nil {
		return nil, fmt.Errorf("%s: expected a chat object", path)
	}
	return c, nil
}

func (s Store) List() ([]*Chat, error) {
	entries, err := os.ReadDir(s.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var chats []*Chat
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		c, err := readChat(filepath.Join(s.Dir, entry.Name()))
		if err == nil {
			chats = append(chats, c)
		}
	}
	sort.SliceStable(chats, func(i, j int) bool {
		return chats[i].Updated.After(chats[j].Updated)
	})
	return chats, nil
}

func (s Store) Delete(id string) error {
	path, err := s.path(id)
	if err != nil {
		return err
	}
	if err := os.Remove(path); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
