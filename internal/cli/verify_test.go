package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"openrouting/internal/projects"
	"openrouting/internal/runner"
)

func (e *env) setupVerification(suites map[string]any) {
	e.writeGlobal(map[string]any{"verification": map[string]any{"ttl_seconds": 30, "suites": suites}})
}

func pyCheck(code string) []any { return []any{python(), "-c", code} }

func TestVerifyNoSuites(t *testing.T) {
	e := setup(t)
	code, _, errS := e.cli(nil, "verify")
	if code != 2 || !strings.Contains(errS, "no verification suites configured") {
		t.Fatalf("code %d\n%s", code, errS)
	}
}

func TestVerifyPassAndFail(t *testing.T) {
	e := setup(t)
	e.setupVerification(map[string]any{
		"ok":  []any{pyCheck("print('fine')")},
		"bad": []any{pyCheck("import sys; print('broken test'); sys.exit(1)"), pyCheck("print('after')")},
	})
	code, out, errS := e.cli(nil, "verify", "ok")
	if code != 0 || !strings.Contains(out, "PASS  [ok]") || !strings.Contains(out, "verification PASSED: 1 of 1") {
		t.Fatalf("code %d\n%s\n%s", code, out, errS)
	}
	if !strings.Contains(errS, "verify [ok]") {
		t.Fatal(errS)
	}
	code, out, errS = e.cli(nil, "verify")
	if code != ExitVerifyFailed || !strings.Contains(out, "FAIL  [bad]") || !strings.Contains(out, "broken test") ||
		!strings.Contains(out, "verification FAILED: 2 of 3") {
		t.Fatalf("code %d\n%s\n%s", code, out, errS)
	}
}

func TestVerifyJSON(t *testing.T) {
	e := setup(t)
	e.setupVerification(map[string]any{"bad": []any{pyCheck("import sys; sys.exit(4)")}})
	code, out, errS := e.cli(nil, "verify", "--json")
	if code != ExitVerifyFailed {
		t.Fatalf("code %d\n%s\n%s", code, out, errS)
	}
	var rep map[string]any
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	checks := rep["checks"].([]any)
	if rep["passed"] != false || len(checks) != 1 || checks[0].(map[string]any)["exit"] != float64(4) {
		t.Fatal(out)
	}
	if _, ok := rep["changed"].([]any); !ok {
		t.Fatal(out)
	}
}

func TestVerifyUnknownSuiteAndBadConfig(t *testing.T) {
	e := setup(t)
	e.setupVerification(map[string]any{"ok": []any{"exit 0"}})
	code, _, errS := e.cli(nil, "verify", "nope")
	if code != 2 || !strings.Contains(errS, "unknown verification suite 'nope' (known: ok)") {
		t.Fatalf("code %d\n%s", code, errS)
	}
	e.setupVerification(map[string]any{"empty": []any{}})
	code, _, errS = e.cli(nil, "verify")
	if code != 2 || !strings.Contains(errS, "non-empty list") {
		t.Fatalf("code %d\n%s", code, errS)
	}
}

func TestVerifyTTLFlag(t *testing.T) {
	e := setup(t)
	e.setupVerification(map[string]any{"slow": []any{pyCheck("import time; time.sleep(30)")}})
	code, out, _ := e.cli(nil, "verify", "--ttl", "1")
	if code != ExitVerifyFailed || !strings.Contains(out, "time limit reached") {
		t.Fatalf("code %d\n%s", code, out)
	}
}

func TestDoctorMentionsVerification(t *testing.T) {
	e := setup(t)
	e.setupVerification(map[string]any{"code": []any{"exit 0"}})
	_, out, _ := e.cli(nil, "doctor")
	if !strings.Contains(out, "verification suites: code") {
		t.Fatal(out)
	}
}

// setupGate writes a config whose "code" kind routes to one fake backend and
// verifies with the given suites.
func (e *env) setupGate(mode string, verifyNames any, suites map[string]any) {
	e.writeGlobal(map[string]any{
		"backends":     map[string]any{"a": fakeBackend(e.t, mode, "")},
		"kinds":        map[string]any{"code": map[string]any{"mode": "write", "route": []any{map[string]any{"backend": "a"}}, "graph": false, "verify": verifyNames}},
		"verification": map[string]any{"ttl_seconds": 30, "suites": suites},
	})
}

func TestGatePasses(t *testing.T) {
	e := setup(t)
	e.setupGate("done", []any{"ok"}, map[string]any{"ok": []any{pyCheck("print('green')")}})
	code, _, errS := e.cli(str(goodBrief), "run", "code")
	if code != 0 || !strings.Contains(errS, "verifying DONE with 1 checks") || !strings.Contains(errS, "verification passed") {
		t.Fatalf("code %d\n%s", code, errS)
	}
	r := e.lastRun()
	if r["outcome"] != "done" || r["verified"] != true {
		t.Fatal(jsonOf(r))
	}
	v := r["verification"].(map[string]any)
	c := v["checks"].([]any)[0].(map[string]any)
	if v["passed"] != true || c["passed"] != true {
		t.Fatal(jsonOf(v))
	}
	if _, has := c["output"]; has {
		t.Fatal("a passed check keeps no output in the ledger: " + jsonOf(c))
	}
}

func TestGateFailsDone(t *testing.T) {
	e := setup(t)
	e.setupGate("done", true, map[string]any{
		"tests": []any{pyCheck("import sys; print('1 test failed'); sys.exit(1)")},
		"lint":  []any{pyCheck("print('clean')")},
	})
	code, out, errS := e.cli(str(goodBrief), "run", "code")
	if code != runner.ExitUnverified {
		t.Fatalf("code %d\n%s\n%s", code, out, errS)
	}
	if !strings.Contains(errS, "1 of 2 verification checks failed") || !strings.Contains(errS, "1 test failed") {
		t.Fatal(errS)
	}
	r := e.lastRun()
	if r["outcome"] != "unverified" || r["status"] != "DONE" || r["verified"] != false || r["exit"] != float64(runner.ExitUnverified) {
		t.Fatal(jsonOf(r))
	}
	checks := r["verification"].(map[string]any)["checks"].([]any)
	if len(checks) != 2 || !strings.Contains(jsonOf(checks), "1 test failed") {
		t.Fatal(jsonOf(checks))
	}
}

func TestGateTellsTheAgent(t *testing.T) {
	e := setup(t)
	e.setupGate("done", []any{"ok"}, map[string]any{"ok": []any{"go vet ./..."}})
	code, out, _ := e.cli(str(goodBrief), "run", "code", "--dry-run")
	if code != 0 || !strings.Contains(out, "# verify: ok (1 checks)") || !strings.Contains(out, "## Verification") ||
		!strings.Contains(out, "- `go vet ./...`") {
		t.Fatalf("code %d\n%s", code, out)
	}
	_, out, _ = e.cli(str(goodBrief), "run", "code", "--dry-run", "--no-verify")
	if strings.Contains(out, "## Verification") || strings.Contains(out, "# verify:") {
		t.Fatal(out)
	}
}

func TestGateSkipped(t *testing.T) {
	e := setup(t)
	failing := map[string]any{"bad": []any{pyCheck("import sys; sys.exit(1)")}}
	e.setupGate("done", []any{"bad"}, failing)
	code, _, errS := e.cli(str(goodBrief), "run", "code", "--no-verify")
	if code != 0 || strings.Contains(errS, "verifying") {
		t.Fatalf("code %d\n%s", code, errS)
	}
	if _, has := e.lastRun()["verification"]; has {
		t.Fatal(jsonOf(e.lastRun()))
	}
	// No DONE, no checks: the run's own outcome stands.
	e.setupGate("nostatus", []any{"bad"}, failing)
	code, _, errS = e.cli(str(goodBrief), "run", "code")
	if code != runner.ExitNoStatus || strings.Contains(errS, "verifying") {
		t.Fatalf("code %d\n%s", code, errS)
	}
}

func TestKindVerifyValidated(t *testing.T) {
	e := setup(t)
	e.setupGate("done", []any{"missing"}, map[string]any{"ok": []any{"exit 0"}})
	code, _, errS := e.cli(str(goodBrief), "run", "code")
	if code != 2 || !strings.Contains(errS, "verify names unknown suite 'missing'") {
		t.Fatalf("code %d\n%s", code, errS)
	}
	e.setupGate("done", "yes", map[string]any{"ok": []any{"exit 0"}})
	code, _, errS = e.cli(str(goodBrief), "run", "code")
	if code != 2 || !strings.Contains(errS, "verify must be true, false or a list") {
		t.Fatalf("code %d\n%s", code, errS)
	}
}

func (e *env) setupCite(cites string, extra map[string]any) {
	b := fakeBackend(e.t, "cite", "")
	b["env"] = map[string]any{"FAKE_CITES": cites}
	cfg := map[string]any{
		"backends": map[string]any{"a": b},
		"kinds":    map[string]any{"code": map[string]any{"mode": "write", "route": []any{map[string]any{"backend": "a"}}, "graph": false}},
	}
	for k, v := range extra {
		cfg[k] = v
	}
	e.writeGlobal(cfg)
}

func TestEvidenceRecorded(t *testing.T) {
	e := setup(t)
	os.WriteFile(filepath.Join(e.work, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644)
	e.setupCite("main.go:3 and missing.go:9", nil)
	code, _, errS := e.cli(str(goodBrief), "run", "code")
	if code != 0 {
		t.Fatalf("code %d\n%s", code, errS)
	}
	if !strings.Contains(errS, "evidence: 2 citations, 1 not found") || !strings.Contains(errS, "citation missing.go:9: no such file") {
		t.Fatal(errS)
	}
	ev := e.lastRun()["evidence"].(map[string]any)
	cites := ev["citations"].([]any)
	if ev["bad_citations"] != float64(1) || len(cites) != 2 || cites[0].(map[string]any)["ok"] != true {
		t.Fatal(jsonOf(ev))
	}
}

func TestEvidenceStrict(t *testing.T) {
	e := setup(t)
	e.setupCite("missing.go:9", map[string]any{"evidence": map[string]any{"strict": true}})
	code, _, errS := e.cli(str(goodBrief), "run", "code")
	if code != runner.ExitUnverified || !strings.Contains(errS, "1 of 1 evidence citations do not exist") {
		t.Fatalf("code %d\n%s", code, errS)
	}
	if r := e.lastRun(); r["outcome"] != "unverified" {
		t.Fatal(jsonOf(r))
	}
	e.setupCite("missing.go:9", map[string]any{"evidence": map[string]any{"strict": "yes"}})
	code, _, errS = e.cli(str(goodBrief), "run", "code")
	if code != 2 || !strings.Contains(errS, "evidence.strict must be true or false") {
		t.Fatalf("code %d\n%s", code, errS)
	}
}

func TestFailureRecorded(t *testing.T) {
	e := setup(t)
	e.setupBackends([]string{"limited"}, map[string]any{"limited": fakeBackend(t, "limit", "")})
	code, _, errS := e.cli(str(goodBrief), "run", "code")
	if code != runner.ExitAllUnavailable || !strings.Contains(errS, "[quota]") {
		t.Fatalf("code %d\n%s", code, errS)
	}
	r := e.lastRun()
	attempts := r["attempts"].([]any)
	if r["failure"] != "quota" || len(attempts) != 1 || attempts[0].(map[string]any)["failure"] != "quota" {
		t.Fatal(jsonOf(r))
	}
	_, out, _ := e.cli(nil, "stats")
	if !strings.Contains(out, "not done: quota 1") {
		t.Fatal(out)
	}
}

func TestRunSendsTrace(t *testing.T) {
	e := setup(t)
	got := make(chan string, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got <- r.URL.Path
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", srv.URL)
	t.Setenv("OTEL_SDK_DISABLED", "")
	e.setupBackends([]string{"a"}, map[string]any{"a": fakeBackend(t, "done", "")})
	code, _, errS := e.cli(str(goodBrief), "run", "code")
	if code != 0 || strings.Contains(errS, "warning") {
		t.Fatalf("code %d\n%s", code, errS)
	}
	select {
	case p := <-got:
		if p != "/v1/traces" {
			t.Fatal(p)
		}
	default:
		t.Fatal("no trace was sent")
	}
}

func TestRoutingLedgerAndStats(t *testing.T) {
	e := setup(t)
	e.setupBackends([]string{"a"}, map[string]any{"a": fakeBackend(t, "done", "")})
	if code, _, errS := e.cli(str(goodBrief), "run", "code"); code != 0 {
		t.Fatalf("code %d\n%s", code, errS)
	}
	r := e.lastRun()
	routing := r["routing"].(map[string]any)
	ctx := r["context"].(map[string]any)
	if routing["selected_by"] != "route" || jsonOf(routing["route"]) != `["a"]` || ctx["brief_bytes"] != float64(len(goodBrief)) {
		t.Fatal(jsonOf(r))
	}
	if code, _, _ := e.cli(str(goodBrief), "run", "code", "--model", "big"); code != 0 {
		t.Fatal(code)
	}
	if sel := e.lastRun()["routing"].(map[string]any)["selected_by"]; sel != "user_model" {
		t.Fatal(sel)
	}
	_, out, _ := e.cli(nil, "stats", "--routing")
	if !strings.Contains(out, "routing baseline: 2 runs") || !strings.Contains(out, "(default)") || !strings.Contains(out, "big") {
		t.Fatal(out)
	}
	_, out, _ = e.cli(nil, "stats", "--json")
	var rep map[string]any
	if err := json.Unmarshal([]byte(out), &rep); err != nil || len(rep["models"].([]any)) != 2 {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestEvalCheck(t *testing.T) {
	e := setup(t)
	code, _, errS := e.cli(nil, "eval", "check")
	if code != 2 || !strings.Contains(errS, "no routing dataset at") {
		t.Fatalf("code %d\n%s", code, errS)
	}
	path := filepath.Join(e.work, "set.jsonl")
	os.WriteFile(path, []byte(`{"id":"a","kind":"code","brief":"Task: x","tier":"cheap","complexity":"low"}`+"\n"), 0o644)
	code, out, errS := e.cli(nil, "eval", "check", "set.jsonl")
	if code != 0 || !strings.Contains(out, "1 cases") || !strings.Contains(out, "tier:       cheap 1") || !strings.Contains(out, "unlabelled: risk 1") {
		t.Fatalf("code %d\n%s\n%s", code, out, errS)
	}
	os.WriteFile(path, []byte(`{"id":"a"}`+"\n"), 0o644)
	code, _, errS = e.cli(nil, "eval", "check", path)
	if code != 2 || !strings.Contains(errS, `"kind" is required`) {
		t.Fatalf("code %d\n%s", code, errS)
	}
}

func TestPreflightCommand(t *testing.T) {
	e := setup(t)
	e.setupBackends([]string{"a"}, map[string]any{"a": fakeBackend(t, "done", "")})
	os.WriteFile(filepath.Join(e.work, "auth.go"), []byte("package x\n"), 0o644)
	brief := "Task: rotate the session token handling in auth.go\nDone when: tests pass\nBudget: 2\nEvidence required: test output\n"
	code, out, errS := e.cli(str(brief), "preflight", "code", "--json")
	if code != 0 {
		t.Fatalf("code %d\n%s", code, errS)
	}
	var r map[string]any
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if r["risk"] == "low" || r["recommended_backend"] != "a" || jsonOf(r["signals"].(map[string]any)["referenced_files"]) != `["auth.go"]` {
		t.Fatal(out)
	}
	code, out, _ = e.cli(str(brief), "preflight", "code")
	if code != 0 || !strings.Contains(out, "security-sensitive") || !strings.Contains(out, "estimated tokens") {
		t.Fatal(out)
	}
	if code, _, errS := e.cli(str(brief), "preflight", "nope"); code != 2 || !strings.Contains(errS, "unknown kind") {
		t.Fatal(errS)
	}
	// Nothing is logged: preflight runs no backend.
	p, _ := projects.Resolve(e.work, false)
	if _, err := os.Stat(p.RunsPath()); err == nil {
		t.Fatal("preflight must not write the ledger")
	}
}

func TestEvalRouting(t *testing.T) {
	e := setup(t)
	e.setupBackends([]string{"a"}, map[string]any{"a": fakeBackend(t, "done", "")})
	path := filepath.Join(e.work, "set.jsonl")
	os.WriteFile(path, []byte(`{"id":"small","kind":"code","brief":"Task: fix a typo","complexity":"low","tier":"strongest"}`+"\n"+
		`{"id":"other","kind":"docs","brief":"Task: x"}`+"\n"), 0o644)
	code, out, errS := e.cli(nil, "eval", "routing", "set.jsonl")
	if code != 0 || !strings.Contains(out, "small") || !strings.Contains(out, "MISS") || !strings.Contains(out, "skipped: unknown kind 'docs'") ||
		!strings.Contains(out, "complexity:   1/1") || !strings.Contains(out, "1 too cheap") {
		t.Fatalf("code %d\n%s\n%s", code, out, errS)
	}
}

func TestDynamicRouting(t *testing.T) {
	e := setup(t)
	write := func(maxTier string) {
		e.writeGlobal(map[string]any{
			"backends": map[string]any{"a": fakeBackend(t, "done", ""), "b": fakeBackend(t, "done", "")},
			"kinds": map[string]any{"code": map[string]any{"mode": "write", "graph": false,
				"route": []any{map[string]any{"backend": "a"}, map[string]any{"backend": "b"}}}},
			"routing": map[string]any{
				"max_tier":  maxTier,
				"preflight": map[string]any{"enabled": true},
				"models":    map[string]any{"a": map[string]any{"cheap": "small", "medium": "mid", "strong": "big", "strongest": "huge"}},
			},
		})
	}
	write("")
	os.WriteFile(filepath.Join(e.work, "login.go"), []byte("package x\n"), 0o644)
	secure := "Task: rotate the password hashing in login.go and migrate the stored hashes\nDone when: tests pass\nBudget: 2\nEvidence required: test output\n"
	code, _, errS := e.cli(str(secure), "run", "code")
	if code != 0 || !strings.Contains(errS, "preflight: complexity") {
		t.Fatalf("code %d\n%s", code, errS)
	}
	r := e.lastRun()
	routing := r["routing"].(map[string]any)
	if routing["selected_by"] != "preflight" || routing["risk"] != "high" || r["model"] == nil || r["model"] == "small" ||
		len(routing["reasons"].([]any)) == 0 || jsonOf(routing["static_route"]) != `["a","b"]` {
		t.Fatal(jsonOf(r))
	}
	// The fallback step keeps its own model: b has no tier map.
	if !strings.HasPrefix(jsonOf(routing["route"]), `["a:`) || !strings.HasSuffix(jsonOf(routing["route"]), `"b"]`) {
		t.Fatal(jsonOf(routing["route"]))
	}

	// routing.max_tier caps the cost.
	write("medium")
	e.cli(str(secure), "run", "code")
	r = e.lastRun()
	if r["model"] != "mid" || !strings.Contains(jsonOf(r["routing"]), "capped at medium") {
		t.Fatal(jsonOf(r))
	}

	// --model, --backend and --no-preflight bypass it.
	e.cli(str(secure), "run", "code", "--model", "mine")
	if r = e.lastRun(); r["model"] != "mine" || r["routing"].(map[string]any)["selected_by"] != "user_model" {
		t.Fatal(jsonOf(r))
	}
	e.cli(str(secure), "run", "code", "--no-preflight")
	if r = e.lastRun(); r["routing"].(map[string]any)["selected_by"] != "route" {
		t.Fatal(jsonOf(r))
	}
	_, out, _ := e.cli(str(secure), "run", "code", "--dry-run")
	if !strings.Contains(out, "# preflight: complexity") || !strings.Contains(out, "a(mid)") {
		t.Fatal(out)
	}
	if code, _, errS := e.cli(str(secure), "run", "code", "--preflight", "--no-preflight"); code == 0 || !strings.Contains(errS, "cannot be used together") {
		t.Fatal(code, errS)
	}
}

func TestEscalation(t *testing.T) {
	e := setup(t)
	check := python() + ` -c "import sys; sys.exit(0 if open('model.txt').read() == 'big' else 1)"`
	write := func(escalation map[string]any, suite string) {
		e.writeGlobal(map[string]any{
			"backends": map[string]any{"a": fakeBackend(t, "model-file", "")},
			"kinds": map[string]any{"code": map[string]any{"mode": "write", "graph": false, "verify": []any{suite},
				"route": []any{map[string]any{"backend": "a", "model": "mid"}}}},
			"verification": map[string]any{"suites": map[string]any{suite: []any{check}}},
			"routing": map[string]any{
				"escalation": escalation,
				"models":     map[string]any{"a": map[string]any{"cheap": "small", "medium": "mid", "strong": "big", "strongest": "huge"}},
			},
		})
	}
	// A lint-style failure goes one tier up: mid -> big, which passes.
	write(map[string]any{"enabled": true}, "lint")
	code, _, errS := e.cli(str(goodBrief), "run", "code")
	if code != 0 || !strings.Contains(errS, "escalating after a verification failure (stronger_model): a:mid -> a:big") {
		t.Fatalf("code %d\n%s", code, errS)
	}
	r := e.lastRun()
	if r["outcome"] != "done" || r["verified"] != true || r["model"] != "big" || len(r["attempts"].([]any)) != 2 {
		t.Fatal(jsonOf(r))
	}
	esc := r["escalations"].([]any)[0].(map[string]any)
	if esc["from"] != "a:mid" || esc["to"] != "a:big" || esc["failed"] != "verification" || esc["tier"] != "strong" {
		t.Fatal(jsonOf(esc))
	}
	// The second prompt carries the failed attempt, not a conversation.
	prompts, _ := os.ReadFile(filepath.Join(e.work, "prompts.txt"))
	second := strings.Split(string(prompts), "=====")[1]
	for _, want := range []string{"## Previous attempt (failed verification)", "A previous agent (a:mid)", "### Failed checks", "[lint]", "### Its final report", "changed model.txt"} {
		if !strings.Contains(second, want) {
			t.Errorf("missing %q in the escalation prompt", want)
		}
	}

	// A security failure jumps to the strongest tier.
	os.Remove(filepath.Join(e.work, "prompts.txt"))
	write(map[string]any{"enabled": true}, "security")
	e.cli(str(goodBrief), "run", "code")
	r = e.lastRun()
	if r["model"] != "huge" || r["outcome"] != "unverified" {
		t.Fatal(jsonOf(r))
	}
	// huge fails too, and there is nothing stronger.
	if len(r["escalations"].([]any)) != 1 {
		t.Fatal(jsonOf(r["escalations"]))
	}

	// A test failure retries the same model first, then escalates.
	write(map[string]any{"enabled": true, "max_attempts": 2}, "unit-tests")
	code, _, errS = e.cli(str(goodBrief), "run", "code")
	r = e.lastRun()
	if code != 0 || !strings.Contains(errS, "a:mid -> a:mid") || !strings.Contains(errS, "a:mid -> a:big") || len(r["attempts"].([]any)) != 3 {
		t.Fatalf("code %d\n%s\n%s", code, errS, jsonOf(r))
	}

	// max_attempts 0, a stop policy and disabled escalation leave the run unverified.
	for _, esc := range []map[string]any{{"enabled": true, "max_attempts": 0}, {"enabled": true, "on_verification_failure": "stop"}, {"enabled": false}} {
		write(esc, "lint")
		code, _, _ = e.cli(str(goodBrief), "run", "code")
		if r = e.lastRun(); code != runner.ExitUnverified || len(r["attempts"].([]any)) != 1 || r["escalations"] != nil {
			t.Fatalf("%v: code %d %s", esc, code, jsonOf(r))
		}
	}
}

func TestSemanticRouting(t *testing.T) {
	e := setup(t)
	e.writeGlobal(map[string]any{
		"backends": map[string]any{"a": fakeBackend(t, "done", "")},
		"kinds":    map[string]any{"review": map[string]any{"mode": "read", "graph": false, "route": []any{map[string]any{"backend": "a"}}}},
		"routing":  map[string]any{"semantic": map[string]any{"enabled": true, "dataset": "set.jsonl"}},
	})
	lines := []string{
		`{"id":"cache-1","kind":"review","brief":"Task: review the cache eviction policy for races","tier":"medium"}`,
		`{"id":"cache-2","kind":"review","brief":"Task: review cache eviction under concurrent writers","tier":"medium"}`,
		`{"id":"cache-3","kind":"review","brief":"Task: review eviction of the cache in the store","tier":"medium"}`,
	}
	os.WriteFile(filepath.Join(e.work, "set.jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o644)
	code, out, errS := e.cli(str("Task: review the cache eviction code"), "preflight", "review")
	if code != 0 || !strings.Contains(out, "similar: cache-") || !strings.Contains(out, "point to medium") {
		t.Fatalf("code %d\n%s\n%s", code, out, errS)
	}
	// eval routing leaves each case out of its own neighbours.
	code, out, errS = e.cli(nil, "eval", "routing", "set.jsonl", "--all")
	if code != 0 || !strings.Contains(out, "semantic routing on") || !strings.Contains(out, "tier:         3/3") {
		t.Fatalf("code %d\n%s\n%s", code, out, errS)
	}
	// A broken dataset turns semantic routing off with a message, not an error.
	os.WriteFile(filepath.Join(e.work, "set.jsonl"), []byte("nope\n"), 0o644)
	code, _, errS = e.cli(str("Task: review the cache eviction code"), "preflight", "review")
	if code != 0 || !strings.Contains(errS, "semantic routing is off") {
		t.Fatalf("code %d\n%s", code, errS)
	}
}

func TestClassifier(t *testing.T) {
	e := setup(t)
	e.writeGlobal(map[string]any{
		"backends": map[string]any{"a": fakeBackend(t, "done", ""), "judge": fakeBackend(t, "classify", "")},
		"kinds":    map[string]any{"review": map[string]any{"mode": "read", "graph": false, "route": []any{map[string]any{"backend": "a"}}}},
		"routing": map[string]any{
			"preflight":  map[string]any{"enabled": true},
			"classifier": map[string]any{"enabled": true, "backend": "judge", "model": "tiny"},
			"models":     map[string]any{"a": map[string]any{"cheap": "small", "medium": "mid", "strong": "big", "strongest": "huge"}},
		},
	})
	vague := "Task: look at it\nDone when: done\nBudget: 1\nEvidence required: none\n"
	run := func(reply string) map[string]any {
		t.Helper()
		t.Setenv("FAKE_CLASSIFY", reply)
		if code, _, errS := e.cli(str(vague), "run", "review"); code != 0 {
			t.Fatalf("code %d\n%s", code, errS)
		}
		return e.lastRun()
	}
	r := run(`{"complexity": "high", "risk": "medium", "tier": "strongest", "confidence": 0.9, "uncertain": false, "reasons": ["vague but big"]}`)
	routing := r["routing"].(map[string]any)
	cls := routing["classifier"].(map[string]any)
	if r["model"] != "huge" || routing["selected_by"] != "classifier" || cls["outcome"] != "applied" || cls["backend"] != "judge" || cls["model"] != "tiny" {
		t.Fatal(jsonOf(r))
	}
	// Unsure: one tier above preflight's (medium, after the ambiguous raise) -> strong.
	r = run(`{"complexity": "low", "risk": "low", "tier": "cheap", "confidence": 0.3, "uncertain": true, "reasons": []}`)
	if r["model"] != "big" || r["routing"].(map[string]any)["classifier"].(map[string]any)["outcome"] != "uncertain" {
		t.Fatal(jsonOf(r))
	}
	// Invalid JSON is ignored; an unavailable classifier keeps the deterministic route.
	for reply, outcome := range map[string]string{"I think it is hard": "invalid", "limit": "unavailable"} {
		r = run(reply)
		routing = r["routing"].(map[string]any)
		if routing["selected_by"] != "preflight" || routing["classifier"].(map[string]any)["outcome"] != outcome || r["outcome"] != "done" {
			t.Fatalf("%s: %s", reply, jsonOf(r))
		}
	}
	// preflight --classify shows it; without the flag no model is asked.
	t.Setenv("FAKE_CLASSIFY", `{"complexity": "medium", "risk": "low", "tier": "medium", "confidence": 0.8, "uncertain": false, "reasons": []}`)
	_, out, _ := e.cli(str(vague), "preflight", "review", "--classify")
	if !strings.Contains(out, "classifier (judge:tiny) put it at medium -> medium tier") {
		t.Fatal(out)
	}
	_, out, _ = e.cli(str(vague), "preflight", "review", "--json")
	if !strings.Contains(out, `"classifier": null`) {
		t.Fatal(out)
	}
}

func TestPolicy(t *testing.T) {
	e := setup(t)
	e.setupBackends([]string{"a", "b"}, map[string]any{"a": fakeBackend(t, "echo-args", ""), "b": fakeBackend(t, "done", "")})
	writePolicy := func(text string) {
		os.MkdirAll(e.home, 0o755)
		os.WriteFile(filepath.Join(e.home, "policy.json"), []byte(text), 0o644)
	}
	audit := func() []map[string]any {
		data, _ := os.ReadFile(filepath.Join(e.home, "audit.jsonl"))
		var out []map[string]any
		for _, l := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			var m map[string]any
			json.Unmarshal([]byte(l), &m)
			out = append(out, m)
		}
		return out
	}
	secretBrief := strings.Replace(goodBrief, "Task: ", "Task: use key AKIAABCDEFGHIJKLMNOP to ", 1)

	// Backend a is not allowed: the route skips it; the secret is redacted.
	writePolicy(`{"backends": ["b"], "secrets": "redact"}`)
	code, _, errS := e.cli(str(secretBrief), "run", "code")
	if code != 0 || !strings.Contains(errS, "policy: skipping a route step: backend a") || !strings.Contains(errS, "redacted from the prompt: AWS access key x1") {
		t.Fatalf("code %d\n%s", code, errS)
	}
	r := e.lastRun()
	if r["backend"] != "b" || r["policy"].(map[string]any)["allowed"] != true {
		t.Fatal(jsonOf(r))
	}
	if a := audit(); len(a) != 1 || a[0]["decision"] != "allow" || jsonOf(a[0]["route"]) != `["b"]` {
		t.Fatal(a)
	}

	// The redacted prompt is what the backend sees.
	writePolicy(`{"secrets": "redact"}`)
	_, out, _ := e.cli(str(secretBrief), "run", "code", "--dry-run")
	if strings.Contains(out, "AKIAABCDEFGHIJKLMNOP") || !strings.Contains(out, "[REDACTED AWS access key]") || !strings.Contains(out, "# policy: allowed") {
		t.Fatal(out)
	}

	// block refuses; write approval needs --approve.
	writePolicy(`{"secrets": "block"}`)
	if code, _, errS = e.cli(str(secretBrief), "run", "code"); code != runner.ExitPolicy || !strings.Contains(errS, "policy blocks them") {
		t.Fatalf("code %d\n%s", code, errS)
	}
	writePolicy(`{"approval": {"write": true}}`)
	if code, _, errS = e.cli(str(goodBrief), "run", "code"); code != runner.ExitPolicy || !strings.Contains(errS, "run it again with --approve") {
		t.Fatalf("code %d\n%s", code, errS)
	}
	if code, _, errS = e.cli(str(goodBrief), "run", "code", "--approve"); code != 0 {
		t.Fatalf("code %d\n%s", code, errS)
	}
	a := audit()
	if last := a[len(a)-1]; last["decision"] != "allow" || last["approved"] != true || a[len(a)-2]["decision"] != "deny" {
		t.Fatal(a)
	}

	// A broken policy refuses every run; policy show and doctor say so.
	writePolicy(`{"max_tier": "huge"}`)
	if code, _, errS = e.cli(str(goodBrief), "run", "code"); code != runner.ExitPolicy || !strings.Contains(errS, "runs are refused while it is broken") {
		t.Fatalf("code %d\n%s", code, errS)
	}
	writePolicy(`{"max_tier": "medium", "backends": ["b"]}`)
	_, out, _ = e.cli(nil, "policy", "show")
	if !strings.Contains(out, `"max_tier": "medium"`) || !strings.Contains(out, "audit.jsonl") {
		t.Fatal(out)
	}
	os.Remove(filepath.Join(e.home, "policy.json"))
	if _, out, _ = e.cli(nil, "policy", "show"); !strings.Contains(out, "no policy") {
		t.Fatal(out)
	}
}

func TestPolicyCapsEscalation(t *testing.T) {
	e := setup(t)
	check := python() + ` -c "import sys; sys.exit(0 if open('model.txt').read() == 'big' else 1)"`
	e.writeGlobal(map[string]any{
		"backends": map[string]any{"a": fakeBackend(t, "model-file", "")},
		"kinds": map[string]any{"code": map[string]any{"mode": "write", "graph": false, "verify": []any{"lint"},
			"route": []any{map[string]any{"backend": "a", "model": "mid"}}}},
		"verification": map[string]any{"suites": map[string]any{"lint": []any{check}}},
		"routing": map[string]any{"escalation": map[string]any{"enabled": true},
			"models": map[string]any{"a": map[string]any{"cheap": "small", "medium": "mid", "strong": "big", "strongest": "huge"}}},
	})
	os.MkdirAll(e.home, 0o755)
	os.WriteFile(filepath.Join(e.home, "policy.json"), []byte(`{"models": ["a:mid", "a:small"]}`), 0o644)
	code, _, errS := e.cli(str(goodBrief), "run", "code")
	if code != runner.ExitUnverified || !strings.Contains(errS, "the policy does not allow a:big") {
		t.Fatalf("code %d\n%s", code, errS)
	}
	os.WriteFile(filepath.Join(e.home, "policy.json"), []byte(`{"max_tier": "medium"}`), 0o644)
	code, _, errS = e.cli(str(goodBrief), "run", "code")
	if code != runner.ExitUnverified || !strings.Contains(errS, "no stronger model") {
		t.Fatalf("code %d\n%s", code, errS)
	}
}
