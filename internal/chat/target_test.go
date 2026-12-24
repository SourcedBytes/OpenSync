package chat

import (
	"slices"
	"testing"

	"openrouting/internal/config"
	"openrouting/internal/ojson"
)

func TestResolveTarget(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	layer, err := ojson.Decode([]byte(`{"backends":{"claude-2":{"extends":"claude","env":{"CLAUDE_CONFIG_DIR":"~/.claude-2"}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Build(layer.(*ojson.Object))
	if err != nil {
		t.Fatal(err)
	}
	target, err := ResolveTarget(cfg, "claude-2")
	if err != nil {
		t.Fatal(err)
	}
	if target.CLI != "claude" {
		t.Errorf("CLI = %q, want claude", target.CLI)
	}
	want := "CLAUDE_CONFIG_DIR=" + home + "/.claude-2" // Only the ~ is replaced.
	if !slices.Contains(target.Env, want) {
		t.Errorf("Env = %q, want entry %q", target.Env, want)
	}
	if _, err := ResolveTarget(cfg, "unknown"); err == nil || err.Error() != `unknown chat account "unknown"` {
		t.Errorf("error = %v, want unknown chat account error", err)
	}
}
