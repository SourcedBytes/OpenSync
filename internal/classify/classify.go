// Package classify asks a model to size a brief when deterministic preflight
// is unsure. The reply must be strict JSON; anything else is ignored, and the
// caller falls back to the deterministic route. The classifier never sees the
// project's files, only the brief and preflight's signals.
package classify

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Verdict is the classifier's answer.
type Verdict struct {
	Complexity string   `json:"complexity"`
	Risk       string   `json:"risk"`
	Tier       string   `json:"tier"`
	Confidence float64  `json:"confidence"`
	Uncertain  bool     `json:"uncertain"`
	Reasons    []string `json:"reasons"`
}

var (
	levels = []string{"low", "medium", "high"}
	tiers  = []string{"cheap", "medium", "strong", "strongest"}
)

// Prompt is the classification request: the brief, what preflight found, and
// the exact JSON shape to answer with.
func Prompt(kind, brief string, signals []string) string {
	var b strings.Builder
	b.WriteString("You are a router. Do not do the task below and do not use any tools. Only judge how hard and how risky it is, ")
	b.WriteString("so the right model can be picked for it.\n\n")
	fmt.Fprintf(&b, "Task kind: %s\n\n<brief>\n%s\n</brief>\n\n", kind, strings.TrimSpace(brief))
	if len(signals) > 0 {
		b.WriteString("A deterministic check found:\n")
		for _, s := range signals {
			b.WriteString("- " + s + "\n")
		}
		b.WriteString("\n")
	}
	b.WriteString(`Reply with one JSON object and nothing else, in exactly this shape:
{"complexity": "low|medium|high", "risk": "low|medium|high", "tier": "cheap|medium|strong|strongest", "confidence": 0.0-1.0, "uncertain": true|false, "reasons": ["short reason", "..."]}

complexity: how much code and reasoning the task needs. risk: what breaks if it is done wrong (security, data loss, wide impact).
tier: the cheapest model tier likely to do it right. Set uncertain to true when the brief does not say enough to judge.
After the JSON, on its own line, write: STATUS: DONE
`)
	return b.String()
}

func oneOf(field, v string, allowed []string) error {
	for _, a := range allowed {
		if v == a {
			return nil
		}
	}
	return fmt.Errorf("%s %q is not one of %s", field, v, strings.Join(allowed, ", "))
}

// Parse reads the reply's JSON object strictly: one object, no unknown
// fields, every label from its allowed set and confidence from 0 to 1.
func Parse(text string) (Verdict, error) {
	start := strings.Index(text, "{")
	end := strings.LastIndex(text, "}")
	if start < 0 || end < start {
		return Verdict{}, errors.New("no JSON object in the reply")
	}
	dec := json.NewDecoder(strings.NewReader(text[start : end+1]))
	dec.DisallowUnknownFields()
	var v Verdict
	if err := dec.Decode(&v); err != nil {
		return Verdict{}, fmt.Errorf("not the expected JSON: %w", err)
	}
	if dec.More() {
		return Verdict{}, errors.New("more than one JSON value in the reply")
	}
	for _, check := range []error{oneOf("complexity", v.Complexity, levels), oneOf("risk", v.Risk, levels), oneOf("tier", v.Tier, tiers)} {
		if check != nil {
			return Verdict{}, check
		}
	}
	if v.Confidence < 0 || v.Confidence > 1 {
		return Verdict{}, fmt.Errorf("confidence %v is not from 0 to 1", v.Confidence)
	}
	return v, nil
}
