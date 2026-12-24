package preflight

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"openrouting/internal/config"
	"openrouting/internal/ojson"
	"openrouting/internal/semantic"
)

func cfgWith(t *testing.T, layer string) *ojson.Object {
	t.Helper()
	l := ojson.NewObject()
	if layer != "" {
		v, err := ojson.Decode([]byte(layer))
		if err != nil {
			t.Fatal(err)
		}
		l = v.(*ojson.Object)
	}
	cfg, err := config.Build(l)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func write(t *testing.T, root, rel, text string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestPaths(t *testing.T) {
	got := Paths("Fix `internal/runner/runner.go:679` and cmd/openroute/ plus main.py, e.g. v1.2, see https://x.io/a.go and README.md.")
	want := []string{"internal/runner/runner.go", "cmd/openroute/", "main.py", "README.md"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("%q", got)
	}
}

func TestSmallTask(t *testing.T) {
	root := t.TempDir()
	write(t, root, "README.md", "hello\n")
	r := Assess(Input{Cfg: cfgWith(t, ""), Kind: "code", Root: root,
		Brief: "Task: fix the typo in README.md\nDone when: spelled right\nBudget: 1\nEvidence required: diff"})
	if r.Complexity != "low" || r.Tier != "cheap" && r.Tier != "medium" {
		t.Fatalf("%+v", r)
	}
	if r.RecommendedBackend == "" || r.Signals.ReferencedFiles[0] != "README.md" {
		t.Fatalf("%+v", r)
	}
}

func TestBroadSecurityTask(t *testing.T) {
	root := t.TempDir()
	for _, p := range []string{"auth/login.go", "auth/login_test.go", "api/server.go", "db/store.go", "cli/main.go"} {
		write(t, root, p, "package x\n")
	}
	cfg := cfgWith(t, `{"verification": {"suites": {"code": ["go test ./..."], "security": ["semgrep"]}},
		"kinds": {"code": {"verify": ["code"]}}}`)
	brief := "Task: refactor password hashing across auth/login.go, api/server.go, db/store.go and cli/main.go, " +
		"and migrate stored hashes\nDone when: tests pass\nBudget: 3\nEvidence required: test output"
	r := Assess(Input{Cfg: cfg, Kind: "code", Root: root, Brief: brief})
	if r.Complexity != "high" || r.Risk != "high" || r.Tier != "strongest" {
		t.Fatalf("%+v", r)
	}
	if strings.Join(r.Verification, ",") != "code,security" {
		t.Fatal(r.Verification)
	}
	joined := strings.Join(r.Reasons, "\n")
	for _, want := range []string{"crosses 4 packages", "security-sensitive", "could lose data", "adds the security suite"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q in\n%s", want, joined)
		}
	}
	if !r.Signals.TestsNearby || r.RecommendedModel != "opus" && r.RecommendedModel != "gpt-6-luna" {
		t.Fatalf("%+v", r)
	}
}

func TestAmbiguousRaisesTier(t *testing.T) {
	cfg := cfgWith(t, `{"routing": {"preflight": {"max_auto_confidence": 0.85, "ambiguous_tier": "medium"}}}`)
	r := Assess(Input{Cfg: cfg, Kind: "review", Brief: "Task: look at it"})
	if r.Confidence >= 0.85 || r.Tier != "medium" || !strings.Contains(strings.Join(r.Reasons, "\n"), "tier rises to medium") {
		t.Fatalf("%+v", r)
	}
}

func TestHistoryRaisesRisk(t *testing.T) {
	var runs []*ojson.Object
	for _, line := range []string{
		`{"kind":"code","outcome":"no_status","status":null}`,
		`{"kind":"code","outcome":"unverified","status":"DONE"}`,
		`{"kind":"code","outcome":"done","status":"DONE"}`,
		`{"kind":"review","outcome":"done","status":"DONE"}`,
	} {
		v, _ := ojson.Decode([]byte(line))
		runs = append(runs, v.(*ojson.Object))
	}
	r := Assess(Input{Cfg: cfgWith(t, ""), Kind: "code", Brief: "Task: x", Runs: runs})
	if r.Signals.HistoryRuns != 3 || r.Signals.HistoryFailRate != 0.667 || !strings.Contains(strings.Join(r.Reasons, "\n"), "67% of the last 3 code runs") {
		t.Fatalf("%+v", r)
	}
}

func TestRecommendUsesCLIForAccounts(t *testing.T) {
	cfg := cfgWith(t, `{"backends": {"claude-2": {"extends": "claude"}},
		"kinds": {"code": {"route": [{"backend": "claude-2"}]}}}`)
	if b, m := Recommend(cfg, "code", "strong"); b != "claude-2" || m != "opus" {
		t.Fatal(b, m)
	}
	cfg = cfgWith(t, `{"kinds": {"code": {"route": [{"backend": "opencode", "model": "p/m"}]}}}`)
	if b, m := Recommend(cfg, "code", "strong"); b != "opencode" || m != "p/m" {
		t.Fatal(b, m)
	}
}

func TestRoutingConfigValidated(t *testing.T) {
	for layer, want := range map[string]string{
		`{"routing": {"escalation": {"enabled": 1}}}`:              "escalation.enabled must be true or false",
		`{"routing": {"escalation": {"max_attempts": 1.5}}}`:       "whole number from 0 to 5",
		`{"routing": {"escalation": {"on_test_failure": "pray"}}}`: "on_test_failure must be one of",
		`{"chat": {"failover": {"accounts": ["nope"]}}}`:           "unknown account 'nope'",
		`{"chat": {"failover": {"enabled": "yes"}}}`:               "failover.enabled must be true or false",
		`{"routing": {"classifier": {"backend": "nope"}}}`:         "classifier.backend: unknown backend 'nope'",
		`{"routing": {"classifier": {"max_confidence": -1}}}`:      "max_confidence must be a number from 0 to 1",
		`{"routing": {"semantic": {"neighbours": 0}}}`:             "neighbours must be a whole number of at least 1",
		`{"routing": {"max_tier": "huge"}}`:                        "max_tier must be one of",
		`{"routing": {"preflight": {"enabled": "yes"}}}`:           "enabled must be true or false",
		`{"routing": {"preflight": {"max_auto_confidence": 2}}}`:   "from 0 to 1",
		`{"routing": {"preflight": {"ambiguous_tier": "huge"}}}`:   "ambiguous_tier must be one of",
		`{"routing": {"models": {"claude": {"huge": "x"}}}}`:       "unknown tier 'huge'",
		`{"routing": {"models": {"claude": {"cheap": ""}}}}`:       "must be a model name",
	} {
		v, _ := ojson.Decode([]byte(layer))
		if _, err := config.Build(v.(*ojson.Object)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", layer, err)
		}
	}
}

func TestGraphSignals(t *testing.T) {
	cfg := cfgWith(t, "")
	brief := "Task: change Store\nDone when: tests pass\nBudget: 2\nEvidence required: test output"
	fresh := &GraphSignals{Seeds: 1, Files: 9, Packages: 5, Relationships: 30, MaxDepth: 4, Fresh: true}
	r := Assess(Input{Cfg: cfg, Kind: "review", Brief: brief, Graph: fresh})
	if r.Complexity == "low" || !strings.Contains(strings.Join(r.Reasons, "\n"), "graph: 5 packages, dependency depth 4") {
		t.Fatalf("%+v", r)
	}
	stale := *fresh
	stale.Fresh, stale.Stale = false, "the last commit is newer than the graph"
	r = Assess(Input{Cfg: cfg, Kind: "review", Brief: brief, Graph: &stale})
	if r.Complexity != "low" || !strings.Contains(strings.Join(r.Reasons, "\n"), "the graph was not used: the last commit is newer") {
		t.Fatalf("%+v", r)
	}
}

func TestSemanticNudge(t *testing.T) {
	cfg := cfgWith(t, `{"routing": {"preflight": {"max_auto_confidence": 0.85, "ambiguous_tier": "medium"}}}`)
	strong := []semantic.Neighbour{{ID: "a", Similarity: 0.7, Tier: "strongest"}, {ID: "b", Similarity: 0.5, Tier: "strongest"}}
	// An uncertain, cheap-looking brief moves one step toward its neighbours, not all the way.
	r := Assess(Input{Cfg: cfg, Kind: "review", Brief: "Task: look at it", Similar: strong})
	if r.Tier != "medium" || !strings.Contains(strings.Join(r.Reasons, "\n"), "2 similar labelled briefs (best 0.70, a) point to strongest, so the tier is medium") ||
		strings.Contains(strings.Join(r.Reasons, "\n"), "tier rises") {
		t.Fatalf("%+v", r)
	}
	// One neighbour, or neighbours that disagree, change nothing: the ambiguous tier applies.
	for _, ns := range [][]semantic.Neighbour{strong[:1], {{ID: "a", Similarity: 0.5, Tier: "cheap"}, {ID: "b", Similarity: 0.5, Tier: "strong"}}} {
		r = Assess(Input{Cfg: cfg, Kind: "review", Brief: "Task: look at it", Similar: ns})
		if !strings.Contains(strings.Join(r.Reasons, "\n"), "tier rises to medium") {
			t.Fatalf("%+v", r)
		}
	}
	// High risk never goes down.
	cheap := []semantic.Neighbour{{ID: "a", Similarity: 0.9, Tier: "cheap"}, {ID: "b", Similarity: 0.9, Tier: "cheap"}}
	r = Assess(Input{Cfg: cfg, Kind: "review", Brief: "Task: drop table users and rotate the password hashes", Similar: cheap})
	if r.Risk != "high" || r.Tier == "cheap" || r.Tier == "medium" {
		t.Fatalf("%+v", r)
	}
	// A confident result ignores the neighbours.
	r = Assess(Input{Cfg: cfgWith(t, `{"routing": {"preflight": {"max_auto_confidence": 0.1}}}`), Kind: "review", Brief: "Task: look at it", Similar: strong})
	if r.Tier != "cheap" || len(r.Similar) != 2 {
		t.Fatalf("%+v", r)
	}
}
