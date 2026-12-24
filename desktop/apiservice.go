package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"sort"
	"sync"
	"syscall"
	"time"

	"openrouting/internal/apikey"
	"openrouting/internal/apiserver"
	"openrouting/internal/config"
	"openrouting/internal/ojson"
)

type APIStatus struct {
	Running          bool
	Port             int
	URL              string
	Requests, Active int64
	Keys             int
	Error            string
}

type APIKeyInfo struct {
	Name, Prefix      string
	Created, LastUsed int64
}

type APIService struct {
	mu      sync.Mutex
	server  *apiserver.Server
	lastErr string

	keysMu sync.Mutex // Separate from mu so handlers can record usage during shutdown.
	store  apikey.Store
	dir    string
}

func NewAPIService() *APIService {
	return &APIService{
		store: apikey.DefaultStore(),
		dir:   filepath.Join(config.Home(), "api-workdir"),
	}
}

func (s *APIService) Status() APIStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.statusLocked()
}

func (s *APIService) statusLocked() APIStatus {
	status := APIStatus{Error: s.lastErr}
	s.keysMu.Lock()
	keys, _ := s.store.List()
	s.keysMu.Unlock()
	status.Keys = len(keys)
	if s.server != nil {
		status.Running = true
		status.Port = s.server.Port()
		status.URL = "http://" + s.server.Addr() + "/v1"
		status.Requests, status.Active = s.server.Stats()
	}
	return status
}

func (s *APIService) Start(port int) (APIStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastErr = ""
	if port < 1 || port > 65535 {
		return s.statusLocked(), fmt.Errorf("port must be between 1 and 65535: %d", port)
	}
	if s.server != nil && s.server.Port() == port {
		return s.statusLocked(), nil
	}
	if err := s.stopLocked(); err != nil {
		return s.statusLocked(), err
	}
	c := apiserver.LocalConfig(func() (*ojson.Object, error) { return config.Load("") }, s.store, s.dir, 4)
	touch := c.Touch
	c.Touch = func(name string) {
		s.keysMu.Lock()
		defer s.keysMu.Unlock()
		touch(name)
	}
	server, err := apiserver.Listen(port, c)
	if err != nil {
		if portInUse(err) {
			err = fmt.Errorf("port %d is already in use (is `openroute serve` running?)", port)
		}
		// Keep it for Status too, so a failed start at launch shows on the API page.
		s.lastErr = err.Error()
		return s.statusLocked(), err
	}
	s.server = server
	go func() {
		if err := <-server.Done(); err != nil {
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.server == server {
				s.server = nil
				s.lastErr = err.Error()
			}
		}
	}()
	return s.statusLocked(), nil
}

func (s *APIService) Stop() (APIStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	err := s.stopLocked()
	return s.statusLocked(), err
}

func (s *APIService) stopLocked() error {
	if s.server == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := s.server.Shutdown(ctx)
	s.server = nil
	return err
}

func (s *APIService) Keys() ([]APIKeyInfo, error) {
	s.keysMu.Lock()
	keys, err := s.store.List()
	s.keysMu.Unlock()
	if err != nil {
		return nil, err
	}
	sort.SliceStable(keys, func(i, j int) bool { return keys[i].Created.After(keys[j].Created) })
	infos := make([]APIKeyInfo, 0, len(keys))
	for _, key := range keys {
		info := APIKeyInfo{Name: key.Name, Prefix: key.Prefix, Created: key.Created.Unix()}
		if !key.LastUsed.IsZero() {
			info.LastUsed = key.LastUsed.Unix()
		}
		infos = append(infos, info)
	}
	return infos, nil
}

func (s *APIService) CreateKey(name string) (string, error) {
	s.keysMu.Lock()
	defer s.keysMu.Unlock()
	token, _, err := s.store.Create(name)
	return token, err
}

func (s *APIService) RevokeKey(name string) error {
	s.keysMu.Lock()
	defer s.keysMu.Unlock()
	return s.store.Revoke(name)
}

func (s *APIService) Models() ([]string, error) {
	cfg, err := config.Load("")
	if err != nil {
		return nil, err
	}
	models := apiserver.ModelsFor(cfg)
	ids := make([]string, 0, len(models))
	for _, model := range models {
		ids = append(ids, model.ID)
	}
	return ids, nil
}

func (s *APIService) ServiceShutdown() error {
	_, err := s.Stop()
	return err
}

// portInUse reports whether a listen failed because the port is taken. Windows
// returns WSAEADDRINUSE, which syscall.EADDRINUSE does not match there.
func portInUse(err error) bool {
	const wsaEADDRINUSE = syscall.Errno(10048)
	return errors.Is(err, syscall.EADDRINUSE) || runtime.GOOS == "windows" && errors.Is(err, wsaEADDRINUSE)
}
