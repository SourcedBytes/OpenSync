package apikey

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestStoreLifecycle(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "config")
	s := Store{Path: filepath.Join(dir, "api-keys.json")}
	if keys, err := s.List(); err != nil || len(keys) != 0 {
		t.Fatalf("List on missing file: got %d keys, err = %v", len(keys), err)
	}

	token, k, err := s.Create("local.Key_1-backup")
	if err != nil {
		t.Fatal(err)
	}
	payload, ok := strings.CutPrefix(token, "or-")
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if !ok || err != nil || len(raw) != 32 {
		t.Fatal("token must have the or- prefix and a 32-byte base64url payload")
	}
	hash := sha256.Sum256([]byte(token))
	if k.Prefix != token[:10] || k.Hash != hex.EncodeToString(hash[:]) || k.Created.IsZero() || !k.LastUsed.IsZero() {
		t.Fatal("Create returned incorrect key metadata")
	}
	if got, ok := s.Verify(token); !ok || got != k {
		t.Fatal("Verify did not return the created key")
	}
	for _, wrong := range []string{token + "A", payload} {
		if _, ok := s.Verify(wrong); ok {
			t.Fatal("Verify accepted a wrong token")
		}
	}

	data, err := os.ReadFile(s.Path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte(token)) {
		t.Fatal("key file contains the plaintext token")
	}
	for path, want := range map[string]os.FileMode{s.Path: 0o600, dir: 0o700} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		// Windows has no Unix permission bits.
		if got := info.Mode().Perm(); runtime.GOOS != "windows" && got != want {
			t.Errorf("%s: mode = %04o, want %04o", path, got, want)
		}
	}

	used := time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC)
	if err := s.Touch(k.Name, used); err != nil {
		t.Fatal(err)
	}
	if got, ok := s.Verify(token); !ok || !got.LastUsed.Equal(used) {
		t.Fatal("Touch did not persist LastUsed")
	}
	if err := s.Revoke(k.Name); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Verify(token); ok {
		t.Fatal("Verify accepted a revoked token")
	}
	if err := s.Revoke(k.Name); err == nil || !strings.Contains(err.Error(), "no API key named") {
		t.Fatalf("Revoke on unknown name: got %v", err)
	}
}

func TestCreateRejectsDuplicateAndInvalidNames(t *testing.T) {
	s := Store{Path: filepath.Join(t.TempDir(), "api-keys.json")}
	name := strings.Repeat("a", 64)
	if _, _, err := s.Create(name); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Create(name); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("Create duplicate: got %v", err)
	}
	for _, invalid := range []string{"", name + "a", "two words", "a/b", "name\n", "\u00e9"} {
		if _, _, err := s.Create(invalid); err == nil {
			t.Errorf("Create accepted invalid name %q", invalid)
		}
	}
}
