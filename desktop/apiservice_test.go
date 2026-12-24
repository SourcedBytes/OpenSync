package main

import (
	"fmt"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestAPIServiceLifecycle(t *testing.T) {
	t.Setenv("OPENROUTING_HOME", t.TempDir())
	s := NewAPIService()
	t.Cleanup(func() {
		if err := s.ServiceShutdown(); err != nil {
			t.Error(err)
		}
	})

	listener, port := apiTestListener(t)
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	status, err := s.Start(port)
	if err != nil {
		t.Fatal(err)
	}
	url := fmt.Sprintf("http://127.0.0.1:%d/v1", port)
	if got := s.Status(); status != got || !got.Running || got.Port != port || got.URL != url {
		t.Fatalf("Start = %+v, Status = %+v; want running at %s", status, got, url)
	}

	client := &http.Client{Timeout: 5 * time.Second}
	getModels := func(token string, want int) {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, url+"/models", nil)
		if err != nil {
			t.Fatal(err)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("GET /models returned %d, want %d", resp.StatusCode, want)
		}
	}
	getModels("", http.StatusUnauthorized)
	token, err := s.CreateKey("desktop-test")
	if err != nil {
		t.Fatal(err)
	}
	getModels(token, http.StatusOK)
	if got := s.Status(); got.Requests < 2 || got.Keys != 1 {
		t.Fatalf("Status = %+v; want at least two requests and one key", got)
	}
	keys, err := s.Keys()
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) != 1 || keys[0].Name != "desktop-test" || keys[0].Prefix == "" ||
		!strings.HasPrefix(token, keys[0].Prefix) || keys[0].Created <= 0 || keys[0].LastUsed <= 0 {
		t.Fatalf("Keys = %+v; want the created key with prefix and usage timestamps", keys)
	}
	if err := s.RevokeKey("desktop-test"); err != nil {
		t.Fatal(err)
	}
	if keys, err := s.Keys(); err != nil || len(keys) != 0 {
		t.Fatalf("Keys after revoke = %v, %v; want no keys", keys, err)
	}
	for i := 0; i < 2; i++ {
		if status, err := s.Stop(); status.Running || err != nil {
			t.Fatalf("Stop %d = %+v, %v; want stopped with no error", i+1, status, err)
		}
	}
}

func TestAPIServiceStartErrors(t *testing.T) {
	t.Setenv("OPENROUTING_HOME", t.TempDir())
	s := NewAPIService()
	listener, port := apiTestListener(t)
	defer listener.Close()
	if status, err := s.Start(port); status.Running || err == nil || !strings.Contains(err.Error(), "already in use") {
		t.Fatalf("Start on occupied port = %+v, %v; want an already-in-use error", status, err)
	}
	if status, err := s.Start(0); status.Running || err == nil {
		t.Fatalf("Start(0) = %+v, %v; want an invalid-port error", status, err)
	}
}

func apiTestListener(t *testing.T) (net.Listener, int) {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	return listener, listener.Addr().(*net.TCPAddr).Port
}
