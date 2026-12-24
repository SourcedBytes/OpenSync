package evalset

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	text := "// comment\n# also a comment\n\n" +
		`{"id": "a", "kind": "code", "brief": "Task: x", "complexity": "high", "risk": "low", "tier": "strong", "verification": ["code"], "outcome": "success"}` + "\r\n" +
		`{"id": "b", "kind": "review", "brief": "Task: y"}` + "\n"
	cases, err := Parse(text)
	if err != nil || len(cases) != 2 {
		t.Fatalf("%v %+v", err, cases)
	}
	if cases[0].Line != 4 || cases[0].Tier != "strong" || len(cases[0].Verification) != 1 || cases[1].Verification != nil {
		t.Fatalf("%+v", cases)
	}
	s := Summarize(cases)
	if s.Kinds["code"] != 1 || s.Unlabelled["tier"] != 1 || s.Unlabelled["verification"] != 1 {
		t.Fatalf("%+v", s)
	}
	if got := Line(s.Complexity, Levels); got != "high 1" {
		t.Fatal(got)
	}
}

func TestParseProblems(t *testing.T) {
	text := strings.Join([]string{
		`not json`,
		`[1]`,
		`{"kind": "code", "brief": "x"}`,
		`{"id": "a", "kind": "code", "brief": ""}`,
		`{"id": "b", "kind": "code", "brief": "x", "tier": "huge"}`,
		`{"id": "c", "kind": "code", "brief": "x", "verification": "code"}`,
		`{"id": "d", "kind": "code", "brief": "x"}`,
		`{"id": "d", "kind": "code", "brief": "x"}`,
	}, "\n")
	cases, err := Parse(text)
	if err == nil || len(cases) != 1 {
		t.Fatalf("%v %+v", err, cases)
	}
	for _, want := range []string{"line 1: not valid JSON", "line 2: must be a JSON object", `line 3: "id" is required`,
		`line 4: "brief" must be a non-empty string`, `line 5: "tier" must be one of cheap, medium, strong, strongest`,
		`line 6: "verification" must be a list`, `line 8: id "d" repeats line 7`} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in\n%v", want, err)
		}
	}
}

func TestExampleFileIsValid(t *testing.T) {
	cases, err := Load(filepath.Join("..", "..", "eval", "routing-eval.example.jsonl"))
	if err != nil || len(cases) < 3 {
		t.Fatalf("%v %d", err, len(cases))
	}
	if _, err := Load(filepath.Join(t.TempDir(), "none.jsonl")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}
