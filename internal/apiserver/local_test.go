package apiserver

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	"openrouting/internal/apikey"
	"openrouting/internal/config"
	"openrouting/internal/ojson"
)

func TestModelsFor(t *testing.T) {
	layer, err := ojson.Decode([]byte(`{"backends":{"claude-2":{"extends":"claude"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Build(layer.(*ojson.Object))
	if err != nil {
		t.Fatal(err)
	}
	models := ModelsFor(cfg)
	for _, want := range []Model{
		{ID: "claude", Account: "claude", CLI: "claude"},
		{ID: "claude-2", Account: "claude-2", CLI: "claude"},
		{ID: "claude-2/sonnet", Account: "claude-2", CLI: "claude", Model: "sonnet"},
	} {
		if !slices.Contains(models, want) {
			t.Errorf("missing model %+v", want)
		}
	}
	for _, model := range models {
		if model.CLI != "claude" && model.CLI != "codex" {
			t.Errorf("non-chat backend model: %+v", model)
		}
	}
}

func TestListen(t *testing.T) {
	s, err := Listen(0, Config{
		Verify: func(token string) (apikey.Key, bool) { return apikey.Key{Name: "test"}, token == "or-x" },
		Models: func() ([]Model, error) { return []Model{{ID: "fake", Account: "fake"}}, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	defer s.Shutdown(ctx)
	if s.Port() <= 0 || s.Addr() != fmt.Sprintf("127.0.0.1:%d", s.Port()) {
		t.Fatalf("Addr() = %q, Port() = %d; want loopback with an assigned port", s.Addr(), s.Port())
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+s.Addr()+"/v1/models", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer or-x")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("GET /v1/models: status %d, want %d", res.StatusCode, http.StatusOK)
	}
	if requests, _ := s.Stats(); requests != 1 {
		t.Errorf("Stats() reports %d requests, want 1", requests)
	}
	if err := s.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	if _, active := s.Stats(); active != 0 {
		t.Errorf("Stats() reports %d active requests after shutdown, want 0", active)
	}
	select {
	case err, ok := <-s.Done():
		if !ok || err != nil {
			t.Fatalf("Done() result = %v, received = %v; want a nil result", err, ok)
		}
	case <-ctx.Done():
		t.Fatal("Done() did not send a result")
	}
	select {
	case _, ok := <-s.Done():
		if ok {
			t.Fatal("Done() sent more than one result")
		}
	case <-ctx.Done():
		t.Fatal("Done() did not close")
	}
}
