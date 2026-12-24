package classify

import (
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	v, err := Parse("Sure.\n```json\n{\"complexity\": \"high\", \"risk\": \"medium\", \"tier\": \"strong\", \"confidence\": 0.8, \"uncertain\": false, \"reasons\": [\"many files\"]}\n```\nSTATUS: DONE")
	if err != nil || v.Tier != "strong" || v.Confidence != 0.8 || len(v.Reasons) != 1 {
		t.Fatal(v, err)
	}
	for text, want := range map[string]string{
		"no json here": "no JSON object",
		`{"complexity": "high", "risk": "low", "tier": "huge", "confidence": 0.5}`:             `tier "huge"`,
		`{"complexity": "big", "risk": "low", "tier": "cheap", "confidence": 0.5}`:             `complexity "big"`,
		`{"complexity": "low", "risk": "low", "tier": "cheap", "confidence": 2}`:               "confidence 2",
		`{"complexity": "low", "risk": "low", "tier": "cheap", "confidence": 1, "extra": 1}`:   "unknown field",
		`{"complexity": "low", "risk": "low", "tier": "cheap", "confidence": 1} {"tier": "x"}`: "more than one JSON value",
		`{"complexity": "low", "risk": "low", "tier": "cheap", "confidence": "high"}`:          "not the expected JSON",
	} {
		if _, err := Parse(text); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", text, err)
		}
	}
}

func TestPrompt(t *testing.T) {
	p := Prompt("code", "Task: x\n", []string{"names 3 files"})
	for _, want := range []string{"Task kind: code", "<brief>\nTask: x\n</brief>", "- names 3 files", `"tier": "cheap|medium|strong|strongest"`, "STATUS: DONE", "Do not do the task"} {
		if !strings.Contains(p, want) {
			t.Errorf("missing %q", want)
		}
	}
}
