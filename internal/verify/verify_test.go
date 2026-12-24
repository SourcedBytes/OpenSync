package verify

import (
	"os/exec"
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

func python() string {
	if _, err := exec.LookPath("python"); err == nil {
		return "python"
	}
	return "python3"
}

func TestParsePorcelain(t *testing.T) {
	out := " M a.go\x00?? new dir/b.go\x00R  new.go\x00old.go\x00A  c.go\x00"
	got := ParsePorcelain(out)
	want := []Change{{" M", "a.go"}, {"??", "new dir/b.go"}, {"R ", "new.go"}, {"A ", "c.go"}}
	if len(got) != len(want) {
		t.Fatalf("%v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%d: %v != %v", i, got[i], want[i])
		}
	}
	if len(ParsePorcelain("")) != 0 {
		t.Fatal("empty output should have no changes")
	}
}

func TestTail(t *testing.T) {
	if Tail("short", 100) != "short" {
		t.Fatal("short text should be kept")
	}
	s := strings.Repeat("line\n", 100) + "last"
	got := Tail(s, 20)
	if !strings.HasPrefix(got, "...\n") || !strings.HasSuffix(got, "last") || len(got) > 25 {
		t.Fatalf("%q", got)
	}
	if strings.Contains(strings.TrimPrefix(got, "...\n"), "...") {
		t.Fatalf("%q", got)
	}
	if Tail(s, 0) != s {
		t.Fatal("0 keeps everything")
	}
}

func TestPlanOrderAndUnknown(t *testing.T) {
	cfg := cfgOf(t, `{"verification": {"suites": {"web": ["npm test"], "code": ["go test ./...", ["go", "vet"]]}}}`)
	if s := strings.Join(Suites(cfg), ","); s != "code,web" {
		t.Fatal(s)
	}
	all, err := Plan(cfg, nil)
	if err != nil || len(all) != 3 || all[0].Suite != "code" || all[2].Suite != "web" {
		t.Fatalf("%v %v", all, err)
	}
	if !all[0].Shell() || all[1].Shell() || all[1].Command != "go vet" {
		t.Fatalf("%+v", all)
	}
	some, err := Plan(cfg, []string{"web"})
	if err != nil || len(some) != 1 || some[0].Command != "npm test" {
		t.Fatalf("%v %v", some, err)
	}
	if _, err := Plan(cfg, []string{"nope"}); err == nil || !strings.Contains(err.Error(), "known: code, web") {
		t.Fatal(err)
	}
}

func TestSettingsDefaults(t *testing.T) {
	s := Settings(cfgOf(t, `{}`))
	if s.TTL != DefaultTTL || s.OutputBytes != DefaultOutputBytes {
		t.Fatalf("%+v", s)
	}
	s = Settings(cfgOf(t, `{"verification": {"ttl_seconds": 7, "output_bytes": 10}}`))
	if s.TTL != 7 || s.OutputBytes != 10 {
		t.Fatalf("%+v", s)
	}
}

func TestRunReportsEveryCheck(t *testing.T) {
	py := python()
	checks := []Check{
		{Suite: "a", Command: "fail", Argv: []string{py, "-c", "import sys; print('boom'); sys.exit(3)"}},
		{Suite: "a", Command: "pass", Argv: []string{py, "-c", "print('ok')"}},
		{Suite: "b", Command: "exit 0"}, // through the shell
	}
	dir := t.TempDir()
	var started []string
	rep := Run(checks, dir, Config{TTL: 30, OutputBytes: 100}, func(c Check, r *Result) {
		if r == nil {
			started = append(started, c.Command)
		}
	})
	if rep.Passed || len(rep.Checks) != 3 || len(started) != 3 {
		t.Fatalf("%+v", rep)
	}
	if strings.Join(rep.Suites, ",") != "a,b" {
		t.Fatal(rep.Suites)
	}
	f := rep.Checks[0]
	if f.Passed || f.Exit == nil || *f.Exit != 3 || !strings.Contains(f.Output, "boom") {
		t.Fatalf("%+v", f)
	}
	if !rep.Checks[1].Passed || !rep.Checks[2].Passed {
		t.Fatalf("%+v", rep.Checks)
	}
	if len(rep.Failed()) != 1 {
		t.Fatal(rep.Failed())
	}
	if rep.GitOK {
		t.Fatal("a temp folder is not a git repo")
	}
	j := ojson.Marshal(rep.JSON())
	if !strings.Contains(j, `"passed": false`) || !strings.Contains(j, `"exit": 3`) {
		t.Fatal(j)
	}
}

func TestRunTimeoutAndMissing(t *testing.T) {
	py := python()
	checks := []Check{
		{Suite: "a", Command: "slow", Argv: []string{py, "-c", "import time; time.sleep(30)"}},
		{Suite: "a", Command: "missing", Argv: []string{"definitely-not-a-real-binary-xyz"}},
	}
	rep := Run(checks, t.TempDir(), Config{TTL: 1, OutputBytes: 100}, nil)
	if rep.Passed || !rep.Checks[0].TimedOut || rep.Checks[0].Passed {
		t.Fatalf("%+v", rep.Checks[0])
	}
	if rep.Checks[1].Error == "" || rep.Checks[1].Passed || rep.Checks[1].Exit != nil {
		t.Fatalf("%+v", rep.Checks[1])
	}
	if !strings.HasPrefix(Describe(rep.Checks[0]), "FAIL") || !strings.Contains(Describe(rep.Checks[0]), "time limit") {
		t.Fatal(Describe(rep.Checks[0]))
	}
}
