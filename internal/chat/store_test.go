package chat

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"openrouting/internal/confidence"
)

func TestChatStoreRoundTrip(t *testing.T) {
	s := Store{Dir: filepath.Join(t.TempDir(), "chats")}
	c := &Chat{
		ID:            NewID(),
		Title:         "Custom title",
		Project:       "project",
		Account:       "account",
		Backend:       "backend",
		Mode:          "mode",
		Model:         "model",
		SessionID:     "session",
		Budget:        100,
		ContextWindow: 1000,
		SeededFrom:    "previous",
		Turns: []Turn{{
			Prompt:        "question",
			Steers:        []string{"clarification"},
			Reply:         "answer",
			Tools:         []string{"tool"},
			Model:         "model",
			Usage:         Usage{Input: 4, CacheWrite: 3, CacheRead: 2, Output: 1},
			ContextTokens: 9,
			Outcome:       confidence.Failed,
			Error:         "interrupted",
			Started:       time.Unix(1, 0).UTC(),
			Ended:         time.Unix(2, 0).UTC(),
		}},
	}
	if !regexp.MustCompile(`^[0-9a-f]{16}$`).MatchString(c.ID) {
		t.Fatalf("NewID() = %q, want 16 lowercase hexadecimal characters", c.ID)
	}
	if err := s.Save(c); err != nil {
		t.Fatal(err)
	}
	if c.Created.IsZero() || !c.Created.Equal(c.Updated) {
		t.Fatalf("first save timestamps: Created = %v, Updated = %v", c.Created, c.Updated)
	}
	created := c.Created
	c.Updated = time.Time{}
	c.Turns[0].Reply = "updated answer"
	if err := s.Save(c); err != nil {
		t.Fatal(err)
	}
	if !c.Created.Equal(created) || c.Updated.Before(created) || c.Title != "Custom title" {
		t.Fatalf("second save: Created = %v, Updated = %v, Title = %q", c.Created, c.Updated, c.Title)
	}
	loaded, err := s.Load(c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(loaded, c) {
		t.Fatalf("Load() = %#v, want %#v", loaded, c)
	}
	info, err := os.Stat(filepath.Join(s.Dir, c.ID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	// Windows has no Unix permission bits.
	if mode := info.Mode().Perm(); runtime.GOOS != "windows" && mode != 0o600 {
		t.Errorf("file mode = %04o, want 0600", mode)
	}
}

func TestChatStoreTitle(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	for _, tc := range []struct{ id, prompt, want string }{
		{"multiline", "First line\r\nSecond line", "First line"},
		{"long", strings.Repeat("\u00e9", 61) + "\nSecond line", strings.Repeat("\u00e9", 60)},
	} {
		t.Run(tc.id, func(t *testing.T) {
			c := &Chat{ID: tc.id, Turns: []Turn{{Prompt: tc.prompt}}}
			if err := s.Save(c); err != nil {
				t.Fatal(err)
			}
			if c.Title != tc.want {
				t.Errorf("Title = %q, want %q", c.Title, tc.want)
			}
		})
	}
}

func TestChatStoreList(t *testing.T) {
	s := Store{Dir: filepath.Join(t.TempDir(), "chats")}
	if got, err := s.List(); got != nil || err != nil {
		t.Fatalf("List() on missing directory = %v, %v; want nil, nil", got, err)
	}
	if err := os.Mkdir(s.Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, c := range []Chat{
		{ID: "a-old", Updated: time.Unix(1, 0)},
		{ID: "z-new", Updated: time.Unix(2, 0)},
	} {
		data, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(s.Dir, c.ID+".json"), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(s.Dir, "corrupt.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	chats, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, c := range chats {
		ids = append(ids, c.ID)
	}
	if want := []string{"z-new", "a-old"}; !reflect.DeepEqual(ids, want) {
		t.Errorf("List() IDs = %v, want %v", ids, want)
	}
}

func TestChatStoreDelete(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	c := &Chat{ID: "delete-me"}
	if err := s.Save(c); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(c.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Load(c.ID); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Load() after Delete() error = %v, want not exist", err)
	}
	if err := s.Delete(c.ID); err != nil {
		t.Errorf("Delete() on missing file: %v", err)
	}
}

func TestChatStoreInvalidIDs(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	for _, id := range []string{"", "a/b", `a\b`, "a..b"} {
		if err := s.Save(&Chat{ID: id}); !errors.Is(err, os.ErrInvalid) {
			t.Errorf("Save(%q) error = %v, want invalid", id, err)
		}
		if _, err := s.Load(id); !errors.Is(err, os.ErrInvalid) {
			t.Errorf("Load(%q) error = %v, want invalid", id, err)
		}
		if err := s.Delete(id); !errors.Is(err, os.ErrInvalid) {
			t.Errorf("Delete(%q) error = %v, want invalid", id, err)
		}
	}
}

func TestChatMetrics(t *testing.T) {
	c := &Chat{ContextWindow: 1000}
	if got, want := c.Score(), confidence.Compute(0, c.ContextWindow, nil); got != want {
		t.Errorf("Score() with no turns = %+v, want %+v", got, want)
	}
	c.Turns = []Turn{
		{Usage: Usage{Input: 20, CacheRead: 10, CacheWrite: 5, Output: 5}},
		{Usage: Usage{Input: 30, Output: 9}},
	}
	if got := c.Used(); got != 79 {
		t.Errorf("Used() = %d, want 79", got)
	}
	for _, tc := range []struct {
		budget, output int64
		want           string
	}{
		{0, 9, ""},
		{100, 9, ""},
		{100, 10, "warn"},
		{100, 30, "over"},
	} {
		c.Budget = tc.budget
		c.Turns[1].Usage.Output = tc.output
		if got := c.BudgetState(); got != tc.want {
			t.Errorf("BudgetState() with %d used of %d = %q, want %q", c.Used(), c.Budget, got, tc.want)
		}
	}
}

func TestChatScoreSkipsTurnWithoutTokens(t *testing.T) {
	c := &Chat{ContextWindow: 1000, Turns: []Turn{
		{ContextTokens: 500, Outcome: confidence.Completed},
		{Prompt: "just started"},
	}}
	if got, want := c.Score(), confidence.Compute(500, 1000, []confidence.Outcome{confidence.Completed}); got != want {
		t.Fatalf("score = %+v, want %+v", got, want)
	}
}
