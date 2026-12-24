package policy

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"openrouting/internal/ojson"
)

func load(t *testing.T, text string) (*Policy, error) {
	t.Helper()
	home := t.TempDir()
	if text != "" {
		os.WriteFile(filepath.Join(home, "policy.json"), []byte(text), 0o644)
	}
	t.Setenv(Env, "")
	os.Unsetenv(Env)
	return Load(home)
}

func steps(labels ...string) []*ojson.Object {
	var out []*ojson.Object
	for _, l := range labels {
		s := ojson.NewObject()
		b, m, _ := strings.Cut(l, ":")
		s.Set("backend", b)
		if m != "" {
			s.Set("model", m)
		} else {
			s.Set("model", nil)
		}
		out = append(out, s)
	}
	return out
}

func TestLoad(t *testing.T) {
	if p, err := load(t, ""); p != nil || err != nil {
		t.Fatal(p, err)
	}
	for text, want := range map[string]string{
		`{"max_tier": "huge"}`:          "max_tier must be one of",
		`{"secrets": "maybe"}`:          "secrets must be",
		`{"models": ["claude"]}`:        "backend:model",
		`{"approval": {"risk": ["x"]}}`: "approval.risk",
		`{"nope": 1}`:                   "unknown field",
		`{`:                             "unexpected EOF",
	} {
		if _, err := load(t, text); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", text, err)
		}
	}
	// A named policy file that is missing is an error, not "no policy".
	t.Setenv(Env, filepath.Join(t.TempDir(), "missing.json"))
	if _, err := Load(t.TempDir()); err == nil {
		t.Fatal("missing named policy accepted")
	}
}

func TestDecide(t *testing.T) {
	p, err := load(t, `{"backends": ["claude", "codex"], "models": ["claude:sonnet", "claude:haiku", "codex:*"],
		"projects": {"allow": ["proj-a", "C:/work/*"], "write": ["proj-a"]},
		"approval": {"risk": ["high"]}, "budget": {"daily_cost_usd": 10, "max_prompt_bytes": 1000}}`)
	if err != nil {
		t.Fatal(err)
	}
	d := p.Decide(Request{Project: "proj-a", Mode: "write", Route: steps("claude:opus", "claude:sonnet", "codex", "opencode:x"), PromptBytes: 10})
	if !d.Allowed || len(d.Route) != 2 || len(d.Dropped) != 2 || !strings.Contains(d.Dropped[0], "claude with opus") || !strings.Contains(d.Dropped[1], "backend opencode") {
		t.Fatalf("%+v", d)
	}
	cases := map[string]Request{
		"is not in the policy's projects.allow":                 {Project: "other", Route: steps("codex")},
		"may not run kinds that edit files":                     {Project: "x", Root: "C:/work/app", Mode: "write", Route: steps("codex")},
		"over the policy's 1000":                                {Project: "proj-a", PromptBytes: 2000, Route: steps("codex")},
		"daily budget of $10.00":                                {Project: "proj-a", SpentTodayUSD: 12, Route: steps("codex")},
		"no step of the route is allowed":                       {Project: "proj-a", Route: steps("claude:opus")},
		"must approve this run (preflight rates the risk high)": {Project: "proj-a", Risk: "high", Route: steps("codex")},
	}
	for want, r := range cases {
		if d := p.Decide(r); d.Allowed || !strings.Contains(strings.Join(d.Denied, "\n"), want) {
			t.Errorf("%s: %+v", want, d)
		}
	}
	if d := p.Decide(Request{Project: "x", Root: "C:/work/app", Mode: "read", Risk: "high", Approved: true, Route: steps("codex")}); !d.Allowed {
		t.Fatalf("%+v", d)
	}
	var none *Policy
	if d := none.Decide(Request{Route: steps("any")}); !d.Allowed || len(d.Route) != 1 {
		t.Fatal(d)
	}
}

func TestTighten(t *testing.T) {
	p := &Policy{MaxTier: "medium"}
	cfg := ojson.NewObject()
	p.Tighten(cfg)
	if cfg.Obj("routing").Str("max_tier") != "medium" {
		t.Fatal(ojson.Marshal(cfg))
	}
	cfg.Obj("routing").Set("max_tier", "cheap")
	p.Tighten(cfg)
	if cfg.Obj("routing").Str("max_tier") != "cheap" {
		t.Fatal("a stricter config cap must stay")
	}
}

func TestFilter(t *testing.T) {
	text := "key AKIAABCDEFGHIJKLMNOP and token ghp_" + strings.Repeat("a", 36) + "\npassword = hunter22\nmail bob@example.com\n" +
		"-----BEGIN RSA PRIVATE KEY-----\nabc\n-----END RSA PRIVATE KEY-----"
	p := &Policy{Secrets: "redact"}
	out, found := p.Filter(text)
	for _, leaked := range []string{"AKIAABCDEFGHIJKLMNOP", "ghp_aaa", "hunter22", "BEGIN RSA"} {
		if strings.Contains(out, leaked) {
			t.Errorf("%q leaked:\n%s", leaked, out)
		}
	}
	if !strings.Contains(out, "bob@example.com") || len(found) != 4 {
		t.Fatalf("%s\n%v", out, found)
	}
	p.PII = true
	if out, _ = p.Filter(text); strings.Contains(out, "bob@example.com") {
		t.Fatal(out)
	}
	if out, found := (&Policy{}).Filter(text); out != text || found != nil {
		t.Fatal("filtering is off by default")
	}
}

func TestAuditAndPrune(t *testing.T) {
	home := t.TempDir()
	p := &Policy{}
	e := ojson.NewObject()
	e.Set("decision", "allow")
	if err := p.Record(home, e); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(home, "audit.jsonl"))
	if strings.TrimSpace(string(data)) != `{"decision": "allow"}` {
		t.Fatal(string(data))
	}
	p.Audit.Path = "off"
	if p.AuditPath(home) != "" {
		t.Fatal("audit off")
	}

	runs := filepath.Join(home, "runs.jsonl")
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.Local)
	os.WriteFile(runs, []byte(`{"time": "2026-10-01T10:00:00"}`+"\n"+`{"time": "2026-12-10T10:00:00"}`+"\n"), 0o644)
	p.Retention.LedgerDays = 30
	if n, err := p.Prune(runs, now); n != 1 || err != nil {
		t.Fatal(n, err)
	}
	data, _ = os.ReadFile(runs)
	if string(data) != `{"time": "2026-12-10T10:00:00"}`+"\n" {
		t.Fatal(string(data))
	}
	if n, _ := p.Prune(runs, now); n != 0 {
		t.Fatal("nothing left to prune")
	}
}
