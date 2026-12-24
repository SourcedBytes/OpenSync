package ledger

import (
	"os"
	"path/filepath"
	"testing"

	"openrouting/internal/ojson"
)

func TestLoadAndSummarize(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "runs.jsonl")
	os.WriteFile(path, []byte(`{"kind":"review","backend":"codex","status":"DONE","seconds":30,"tokens":{"input":100,"cost_usd":0.004},"fallbacks":["claude:unavailable"]}
not json
[1, 2]
{"kind":"code","backend":"claude","status":"BLOCKED","seconds":90,"tokens":{},"fallbacks":[]}
{"kind":"review","backend":"codex","status":"DONE","seconds":15.5,"tokens":{"input":50,"output":7,"cost_usd":0.003},"fallbacks":[]}
`), 0o644)
	runs := Load([]string{path, filepath.Join(dir, "missing.jsonl")})
	if len(runs) != 3 {
		t.Fatalf("loaded %d runs, want 3", len(runs))
	}
	groups, fallbacks := Summarize(runs)
	if fallbacks != 1 || len(groups) != 2 {
		t.Fatalf("fallbacks %d, groups %d", fallbacks, len(groups))
	}
	c, x := groups[0], groups[1]
	if ojson.Str(c.Backend) != "claude" || c.Runs != 1 || c.Done != 0 || c.Seconds != 90 || c.TokenText() != "" {
		t.Fatalf("claude group: %+v", c)
	}
	if ojson.Str(x.Backend) != "codex" || ojson.Str(x.Kind) != "review" || x.Runs != 2 || x.Done != 2 || x.Seconds != 45.5 {
		t.Fatalf("codex group: %+v", x)
	}
	if got := x.TokenText(); got != "input=150, cost_usd=0.01, output=7" {
		t.Fatalf("tokens %q", got)
	}
}

func TestUnverifiedIsNotDone(t *testing.T) {
	runs := Load(nil)
	for _, line := range []string{
		`{"backend":"a","kind":"code","outcome":"done","status":"DONE"}`,
		`{"backend":"a","kind":"code","outcome":"unverified","status":"DONE","verified":false}`,
		`{"backend":"a","kind":"code","outcome":"no_status","status":null}`,
	} {
		v, _ := ojson.Decode([]byte(line))
		runs = append(runs, v.(*ojson.Object))
	}
	groups, _ := Summarize(runs)
	if len(groups) != 1 || groups[0].Runs != 3 || groups[0].Done != 1 {
		t.Fatalf("%+v", groups[0])
	}
	if Result(runs[0]) != "DONE" || Result(runs[1]) != "UNVERIFIED" || Result(runs[2]) != "no_status" {
		t.Fatal(Result(runs[0]), Result(runs[1]), Result(runs[2]))
	}
}

func TestFailureCounts(t *testing.T) {
	var runs []*ojson.Object
	for _, line := range []string{
		`{"outcome":"done","status":"DONE","failure":null}`,
		`{"outcome":"unavailable","status":null,"failure":"quota"}`,
		`{"outcome":"unavailable","status":null,"failure":"quota"}`,
		`{"outcome":"unavailable","status":null,"failure":"auth"}`,
		`{"outcome":"unavailable","status":null}`,
		`{"outcome":"done","status":"BLOCKED"}`,
		`{"outcome":"failed","status":null}`,
	} {
		v, _ := ojson.Decode([]byte(line))
		runs = append(runs, v.(*ojson.Object))
	}
	if got := CountsText(FailureCounts(runs)); got != "quota 2, auth 1, blocked 1, crash 1, unavailable 1" {
		t.Fatal(got)
	}
	if Result(runs[1]) != "quota" || Result(runs[5]) != "BLOCKED" || Result(runs[0]) != "DONE" {
		t.Fatal(Result(runs[1]), Result(runs[5]))
	}
}

func TestRouting(t *testing.T) {
	var runs []*ojson.Object
	for _, line := range []string{
		`{"backend":"claude","model":"sonnet","outcome":"done","status":"DONE","seconds":10,"prompt_bytes":1000,"tokens":{"input":100,"output":50,"cost_usd":0.5},"verified":true,"fallbacks":[],"routing":{"selected_by":"route"},"evidence":{"changes":[{"path":"a"},{"path":"b","preexisting":true}]}}`,
		`{"backend":"claude","model":"sonnet","outcome":"unverified","status":"DONE","seconds":20,"prompt_bytes":3000,"tokens":{"total":300},"verified":false,"fallbacks":["codex:unavailable"],"routing":{"selected_by":"user_model"},"failure":"unverified"}`,
		`{"backend":"codex","model":null,"outcome":"unavailable","status":null,"seconds":1,"tokens":{},"failure":"quota"}`,
		`{"kind":"broken"}`,
	} {
		v, _ := ojson.Decode([]byte(line))
		runs = append(runs, v.(*ojson.Object))
	}
	models := Routing(runs)
	if len(models) != 2 {
		t.Fatalf("%+v", models)
	}
	s := models[0]
	if s.Backend != "claude" || s.Model != "sonnet" || s.Runs != 2 || s.Done != 1 || s.Verified != 2 || s.VerifiedPassed != 1 ||
		s.Fallbacks != 1 || s.Overrides != 1 || s.Tokens != 450 || s.CostUSD != 0.5 || s.FilesChanged != 1 || s.Failures["unverified"] != 1 {
		t.Fatalf("%+v", s)
	}
	j := s.JSON()
	if j.Val("done_rate") != 0.5 || j.Val("verified_rate") != 0.5 || j.Val("avg_prompt_bytes") != int64(2000) {
		t.Fatal(ojson.Marshal(j))
	}
	c := models[1]
	if c.Model != "" || c.VerifiedRate() != -1 || c.JSON().Val("verified_rate") != nil || c.Failures["quota"] != 1 {
		t.Fatalf("%+v", c)
	}
}
