package apiserver

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"openrouting/internal/accounts"
	"openrouting/internal/apikey"
	"openrouting/internal/chat"
	"openrouting/internal/ojson"
)

func ModelsFor(cfg *ojson.Object) []Model {
	tiers := chat.SettingsFrom(cfg).Tiers
	var models []Model
	for _, account := range accounts.List(cfg) {
		if !chat.SupportsChat(account.CLI) {
			continue
		}
		name, cli := account.Name, account.CLI.Name
		models = append(models, Model{ID: name, Account: name, CLI: cli})
		for _, tier := range tiers[cli] {
			models = append(models, Model{ID: name + "/" + tier.Model, Account: name, CLI: cli, Model: tier.Model})
		}
	}
	return models
}

func LocalConfig(load func() (*ojson.Object, error), store apikey.Store, dir string, maxConcurrent int) Config {
	return Config{
		Verify: store.Verify,
		Touch:  func(name string) { _ = store.Touch(name, time.Now().UTC()) },
		Models: func() ([]Model, error) {
			cfg, err := load()
			if err != nil {
				return nil, err
			}
			return ModelsFor(cfg), nil
		},
		Target: func(account string) (chat.Target, error) {
			cfg, err := load()
			if err != nil {
				return chat.Target{}, err
			}
			return chat.ResolveTarget(cfg, account)
		},
		Start: func(spec chat.Spec, prompt string) (chat.Runner, error) {
			run, err := chat.StartTurn(spec, prompt)
			if err != nil {
				return nil, err
			}
			return run, nil
		},
		Dir:           dir,
		MaxConcurrent: maxConcurrent,
	}
}

type Server struct {
	http     *http.Server
	addr     *net.TCPAddr
	done     chan error
	requests atomic.Int64
	active   atomic.Int64

	mu      sync.Mutex
	drained chan struct{} // Set when shutdown stops admitting handlers.
}

func Listen(port int, c Config) (*Server, error) {
	if c.Dir != "" {
		if err := os.MkdirAll(c.Dir, 0700); err != nil {
			return nil, err
		}
	}
	listener, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return nil, err
	}
	s := &Server{addr: listener.Addr().(*net.TCPAddr), done: make(chan error, 1)}
	handler := New(c)
	s.http = &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			s.mu.Lock()
			if s.drained != nil {
				s.mu.Unlock()
				http.Error(w, "Server shutting down", http.StatusServiceUnavailable)
				return
			}
			s.requests.Add(1)
			s.active.Add(1)
			s.mu.Unlock()
			defer func() {
				s.mu.Lock()
				if s.active.Add(-1) == 0 && s.drained != nil {
					close(s.drained)
				}
				s.mu.Unlock()
			}()
			handler.ServeHTTP(w, r)
		}),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		err := s.http.Serve(listener)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		s.done <- err
		close(s.done)
	}()
	return s, nil
}

func (s *Server) Addr() string { return s.addr.String() }

func (s *Server) Port() int { return s.addr.Port }

// Done receives the Serve result (nil on shutdown), then closes.
func (s *Server) Done() <-chan error { return s.done }

func (s *Server) Stats() (requests, active int64) {
	return s.requests.Load(), s.active.Load()
}

func (s *Server) Shutdown(ctx context.Context) error {
	err := s.http.Shutdown(ctx)
	if err != nil {
		_ = s.http.Close()
	}
	// Give canceled handlers time to stop their CLIs even after Close returns.
	s.mu.Lock()
	if s.drained == nil {
		s.drained = make(chan struct{})
		if s.active.Load() == 0 {
			close(s.drained)
		}
	}
	s.mu.Unlock()
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	select {
	case <-s.drained:
	case <-timer.C:
	}
	return err
}
