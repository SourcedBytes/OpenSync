// Package evalset reads the routing evaluation dataset: real, anonymized
// briefs labelled with the kind, complexity, risk, model tier and
// verification suites they should get. Every routing change (preflight,
// dynamic selection, semantic routing, the classifier) is scored against it.
//
// The file is JSON Lines, one case per line:
//
//	{"id": "auth-refactor-1", "kind": "code", "brief": "Task: ...",
//	 "complexity": "high", "risk": "high", "tier": "strong",
//	 "verification": ["code", "security"], "outcome": "success"}
//
// Blank lines and lines starting with // or # are skipped.
package evalset

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"openrouting/internal/ojson"
	"openrouting/internal/py"
)

// FileName is the dataset's default name in a project's knowledge folder.
const FileName = "routing-eval.jsonl"

// Levels are the allowed complexity and risk labels, lowest first.
var Levels = []string{"low", "medium", "high"}

// Tiers are the allowed model tiers, cheapest first.
var Tiers = []string{"cheap", "medium", "strong", "strongest"}

// Outcomes are the allowed outcome labels.
var Outcomes = []string{"success", "failure"}

// Case is one labelled brief.
type Case struct {
	Line         int
	ID           string
	Kind         string
	Brief        string
	Complexity   string // "" when not labelled
	Risk         string
	Tier         string
	Verification []string // nil when not labelled
	Outcome      string
	Notes        string
}

// Error is a problem with the dataset, naming the line.
type Error struct {
	Line int
	Msg  string
}

func (e *Error) Error() string { return fmt.Sprintf("line %d: %s", e.Line, e.Msg) }

// Load reads and checks a dataset file.
func Load(path string) ([]Case, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Parse(string(data))
}

// Parse reads and checks dataset text. Every problem is reported, joined.
func Parse(text string) ([]Case, error) {
	var cases []Case
	var problems []string
	ids := map[string]int{}
	for i, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		n := i + 1
		t := py.Strip(line)
		if t == "" || strings.HasPrefix(t, "//") || strings.HasPrefix(t, "#") {
			continue
		}
		c, err := parseLine(n, t)
		if err != nil {
			problems = append(problems, err.Error())
			continue
		}
		if prev, dup := ids[c.ID]; dup {
			problems = append(problems, (&Error{n, fmt.Sprintf("id %q repeats line %d", c.ID, prev)}).Error())
			continue
		}
		ids[c.ID] = n
		cases = append(cases, c)
	}
	if len(problems) > 0 {
		return cases, fmt.Errorf("%s", strings.Join(problems, "\n"))
	}
	return cases, nil
}

func parseLine(n int, line string) (Case, error) {
	v, err := ojson.Decode([]byte(line))
	if err != nil {
		return Case{}, &Error{n, "not valid JSON: " + err.Error()}
	}
	o, ok := v.(*ojson.Object)
	if !ok {
		return Case{}, &Error{n, "must be a JSON object"}
	}
	c := Case{Line: n}
	str := func(key string, required bool) (string, error) {
		raw, has := o.Get(key)
		if !has || raw == nil {
			if required {
				return "", &Error{n, fmt.Sprintf("%q is required", key)}
			}
			return "", nil
		}
		s, ok := raw.(string)
		if !ok || (required && py.Strip(s) == "") {
			return "", &Error{n, fmt.Sprintf("%q must be a non-empty string", key)}
		}
		return s, nil
	}
	oneOf := func(key string, allowed []string) (string, error) {
		s, err := str(key, false)
		if err != nil || s == "" {
			return s, err
		}
		for _, a := range allowed {
			if s == a {
				return s, nil
			}
		}
		return "", &Error{n, fmt.Sprintf("%q must be one of %s", key, strings.Join(allowed, ", "))}
	}
	if c.ID, err = str("id", true); err != nil {
		return c, err
	}
	if c.Kind, err = str("kind", true); err != nil {
		return c, err
	}
	if c.Brief, err = str("brief", true); err != nil {
		return c, err
	}
	if c.Complexity, err = oneOf("complexity", Levels); err != nil {
		return c, err
	}
	if c.Risk, err = oneOf("risk", Levels); err != nil {
		return c, err
	}
	if c.Tier, err = oneOf("tier", Tiers); err != nil {
		return c, err
	}
	if c.Outcome, err = oneOf("outcome", Outcomes); err != nil {
		return c, err
	}
	if c.Notes, err = str("notes", false); err != nil {
		return c, err
	}
	if raw, has := o.Get("verification"); has && raw != nil {
		list, ok := raw.([]any)
		if !ok {
			return c, &Error{n, `"verification" must be a list of suite names`}
		}
		c.Verification = []string{}
		for _, s := range list {
			name, ok := s.(string)
			if !ok || name == "" {
				return c, &Error{n, `"verification" must be a list of suite names`}
			}
			c.Verification = append(c.Verification, name)
		}
	}
	return c, nil
}

// Summary counts the cases per kind and per label value.
type Summary struct {
	Cases      int
	Kinds      map[string]int
	Complexity map[string]int
	Risk       map[string]int
	Tier       map[string]int
	Outcome    map[string]int
	Unlabelled map[string]int // label name -> cases without it
}

// Summarize counts the cases.
func Summarize(cases []Case) Summary {
	s := Summary{Cases: len(cases), Kinds: map[string]int{}, Complexity: map[string]int{}, Risk: map[string]int{},
		Tier: map[string]int{}, Outcome: map[string]int{}, Unlabelled: map[string]int{}}
	count := func(m map[string]int, label, value string) {
		if value == "" {
			s.Unlabelled[label]++
			return
		}
		m[value]++
	}
	for _, c := range cases {
		s.Kinds[c.Kind]++
		count(s.Complexity, "complexity", c.Complexity)
		count(s.Risk, "risk", c.Risk)
		count(s.Tier, "tier", c.Tier)
		count(s.Outcome, "outcome", c.Outcome)
		if c.Verification == nil {
			s.Unlabelled["verification"]++
		}
	}
	return s
}

// Line is "a 3, b 1" with keys in the given order, then any others sorted.
func Line(m map[string]int, order []string) string {
	var parts []string
	seen := map[string]bool{}
	for _, k := range order {
		if m[k] > 0 {
			parts = append(parts, fmt.Sprintf("%s %d", k, m[k]))
		}
		seen[k] = true
	}
	var rest []string
	for k := range m {
		if !seen[k] {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	for _, k := range rest {
		parts = append(parts, fmt.Sprintf("%s %d", k, m[k]))
	}
	if len(parts) == 0 {
		return "-"
	}
	return strings.Join(parts, ", ")
}
