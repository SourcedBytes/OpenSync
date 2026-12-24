package cli

import (
	"bytes"
	"slices"
	"strings"
	"testing"
	"time"

	"openrouting/internal/apikey"
)

func TestAPIKeyCommands(t *testing.T) {
	t.Setenv("OPENROUTING_HOME", t.TempDir())
	var out bytes.Buffer
	previous := Stdout
	Stdout = &out
	t.Cleanup(func() { Stdout = previous })

	if code, err := cmdKeyCreate("test-key"); code != 0 || err != nil {
		t.Fatalf("create: code %d, err %v", code, err)
	}
	token, notice, ok := strings.Cut(out.String(), "\n")
	if !ok || token == "" || notice != "Save this key now: it is not shown again.\n" {
		t.Fatal("create did not print a token and the one-time notice")
	}
	store := apikey.DefaultStore()
	key, ok := store.Verify(token)
	if !ok || key.Name != "test-key" {
		t.Fatal("created token did not verify for test-key")
	}

	out.Reset()
	if code, err := cmdKeyList(); code != 0 || err != nil {
		t.Fatalf("list: code %d, err %v", code, err)
	}
	header := []string{"NAME", "PREFIX", "CREATED", "LAST", "USED"}
	want := append(slices.Clone(header), key.Name, key.Prefix, key.Created.UTC().Format(time.RFC3339), "never")
	if !slices.Equal(strings.Fields(out.String()), want) {
		t.Fatal("list did not print the expected header and key metadata")
	}

	if code, err := cmdKeyRevoke("test-key"); code != 0 || err != nil {
		t.Fatalf("revoke: code %d, err %v", code, err)
	}
	if _, ok := store.Verify(token); ok {
		t.Fatal("revoked token still verifies")
	}
	out.Reset()
	if code, err := cmdKeyList(); code != 0 || err != nil {
		t.Fatalf("list after revoke: code %d, err %v", code, err)
	}
	if !slices.Equal(strings.Fields(out.String()), header) {
		t.Fatal("list after revoke should only print the header")
	}
}
