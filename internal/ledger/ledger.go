// Package ledger reads the run ledger (each project's runs.jsonl) and totals
// it per backend and kind, for `openroute stats` and the TUI's History tab.
package ledger

import (
	"sort"
	"strconv"
	"strings"

	"openrouting/internal/ojson"
	"openrouting/internal/projects"
	"openrouting/internal/py"
)

// Load reads every JSON object line of the given files, in order. Missing
// files and lines that are not JSON objects are skipped.
func Load(paths []string) []*ojson.Object {
	var runs []*ojson.Object
	for _, p := range paths {
		text, err := projects.ReadText(p)
		if err != nil {
			continue
		}
		for _, line := range py.SplitLines(text) {
			v, err := ojson.Decode([]byte(line))
			if err != nil {
				continue
			}
			if o, ok := v.(*ojson.Object); ok {
				runs = append(runs, o)
			}
		}
	}
	return runs
}

// Group is the totals for one backend and kind.
type Group struct {
	Backend, Kind any
	Runs, Done    int
	Seconds       float64
	TokenNames    []string // in first-seen order
	Tokens        map[string]float64
}

// Number reads a ledger number; true and false count as 1 and 0, as in Python.
func Number(v any) (float64, bool) {
	if b, ok := v.(bool); ok {
		if b {
			return 1, true
		}
		return 0, true
	}
	return ojson.Float(v)
}

// IsDone reports whether a run counts as done: the backend reported DONE and
// no verification check failed afterwards.
func IsDone(r *ojson.Object) bool {
	return r.Val("status") == "DONE" && r.Val("outcome") != "unverified"
}

// Result is the word that sums a run up: its STATUS, UNVERIFIED when the
// checks failed after a DONE, or else its outcome.
func Result(r *ojson.Object) string {
	if r.Val("outcome") == "unverified" {
		return "UNVERIFIED"
	}
	if r.Val("status") != nil {
		return ojson.Str(r.Val("status"))
	}
	if f := Failure(r); f != "" {
		return f
	}
	if o, ok := r.Val("outcome").(string); ok {
		return o
	}
	return ""
}

// Failure is why a run did not end in a plain DONE ("" when it did): its
// "failure" field, or for runs logged before that field existed, a class
// read from its outcome and status.
func Failure(r *ojson.Object) string {
	if f, ok := r.Val("failure").(string); ok {
		return f
	}
	if r.Has("failure") { // null: a plain DONE
		return ""
	}
	switch r.Val("outcome") {
	case "done":
		switch r.Val("status") {
		case "BLOCKED":
			return "blocked"
		case "BUDGET_EXHAUSTED":
			return "budget"
		}
		return ""
	case "unverified":
		return "unverified"
	case "timeout", "missing", "no_status":
		return ojson.Str(r.Val("outcome"))
	case "unavailable":
		return "unavailable" // quota, auth or rate limit; older runs did not say which
	case nil:
		return ""
	}
	return "crash"
}

// FailureCounts counts the runs per failure class, most common first (ties by name).
func FailureCounts(runs []*ojson.Object) []Count {
	index := map[string]int{}
	for _, r := range runs {
		if f := Failure(r); f != "" {
			index[f]++
		}
	}
	out := make([]Count, 0, len(index))
	for name, n := range index {
		out = append(out, Count{name, n})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].N != out[j].N {
			return out[i].N > out[j].N
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// Count is a name and how many times it occurred.
type Count struct {
	Name string
	N    int
}

// CountsText is "quota 3, auth 1", or "" for none.
func CountsText(counts []Count) string {
	parts := make([]string, 0, len(counts))
	for _, c := range counts {
		parts = append(parts, c.Name+" "+strconv.Itoa(c.N))
	}
	return strings.Join(parts, ", ")
}

// Summarize totals runs per backend and kind, sorted by backend then kind,
// and counts the runs that used a fallback.
func Summarize(runs []*ojson.Object) (groups []*Group, fallbacks int) {
	index := map[string]*Group{}
	for _, r := range runs {
		b, k := r.Val("backend"), r.Val("kind")
		key := ojson.Repr(b) + "\x00" + ojson.Repr(k)
		g := index[key]
		if g == nil {
			g = &Group{Backend: b, Kind: k, Tokens: map[string]float64{}}
			index[key] = g
			groups = append(groups, g)
		}
		g.Runs++
		if IsDone(r) {
			g.Done++
		}
		if s, ok := Number(r.Val("seconds")); ok {
			g.Seconds += s
		}
		if t := r.Obj("tokens"); t != nil {
			for _, n := range t.Keys() {
				if v, ok := Number(t.Val(n)); ok {
					if _, seen := g.Tokens[n]; !seen {
						g.TokenNames = append(g.TokenNames, n)
					}
					g.Tokens[n] += v
				}
			}
		}
		if ojson.Truthy(r.Val("fallbacks")) {
			fallbacks++
		}
	}
	sort.SliceStable(groups, func(i, j int) bool {
		bi, bj := ojson.Str(groups[i].Backend), ojson.Str(groups[j].Backend)
		if bi != bj {
			return bi < bj
		}
		return ojson.Str(groups[i].Kind) < ojson.Str(groups[j].Kind)
	})
	return groups, fallbacks
}

// TokenText is "name=value, ..." with cost_usd rounded to cents.
func (g *Group) TokenText() string {
	var tok []string
	for _, n := range g.TokenNames {
		v := g.Tokens[n]
		if n == "cost_usd" {
			tok = append(tok, n+"="+py.FloatRepr(py.Round(v, 2)))
		} else {
			tok = append(tok, n+"="+strconv.FormatInt(int64(v), 10))
		}
	}
	return strings.Join(tok, ", ")
}
