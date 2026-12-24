package config

import (
	"strings"
	"testing"

	"openrouting/internal/ojson"
)

func cfgOf(t *testing.T, text string) *ojson.Object {
	t.Helper()
	v, err := ojson.Decode([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return v.(*ojson.Object)
}

func TestValidateVerification(t *testing.T) {
	good := []string{
		`{}`,
		`{"verification": {"suites": {}}}`,
		`{"verification": {"ttl_seconds": 5, "output_bytes": 0, "suites": {"code": ["go test ./...", ["go", "vet", "./..."]]}}}`,
	}
	for _, g := range good {
		if err := validateVerification(cfgOf(t, g)); err != nil {
			t.Fatalf("%s: %v", g, err)
		}
	}
	bad := map[string]string{
		`{"verification": []}`:                                "must be an object",
		`{"verification": {"ttl_seconds": 0}}`:                "ttl_seconds",
		`{"verification": {"ttl_seconds": true}}`:             "ttl_seconds",
		`{"verification": {"output_bytes": -1}}`:              "output_bytes",
		`{"verification": {"suites": []}}`:                    "suites must be an object",
		`{"verification": {"suites": {"x": []}}}`:             "non-empty list",
		`{"verification": {"suites": {"x": "go test"}}}`:      "non-empty list",
		`{"verification": {"suites": {"x": [" "]}}}`:          "empty command",
		`{"verification": {"suites": {"x": [[]]}}}`:           "empty list",
		`{"verification": {"suites": {"x": [["go", 1]]}}}`:    "must be strings",
		`{"verification": {"suites": {"x": [{"cmd": "a"}]}}}`: "command string or a list",
	}
	for text, want := range bad {
		err := validateVerification(cfgOf(t, text))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s: got %v, want %q", text, err, want)
		}
	}
}
