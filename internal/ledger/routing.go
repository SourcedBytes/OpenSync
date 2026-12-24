package ledger

import (
	"sort"

	"openrouting/internal/ojson"
)

// ModelStats is the routing baseline for one backend and model: how often
// its runs ended done, passed verification, failed and why, and what they
// cost. It is what every later routing change is measured against.
type ModelStats struct {
	Backend, Model string
	Runs, Done     int
	// Verified counts runs whose verification checks ran; VerifiedPassed those that passed.
	Verified, VerifiedPassed int
	Fallbacks                int // runs that reached this backend after a fallback
	Overrides                int // runs where the user picked the backend or model
	Seconds                  float64
	Tokens                   float64 // total tokens, cache included
	CostUSD                  float64
	PromptBytes              float64
	FilesChanged             float64
	Failures                 map[string]int
}

// DoneRate is Done / Runs, or 0 without runs.
func (m *ModelStats) DoneRate() float64 { return ratio(m.Done, m.Runs) }

// VerifiedRate is VerifiedPassed / Verified, or -1 when no checks ran.
func (m *ModelStats) VerifiedRate() float64 {
	if m.Verified == 0 {
		return -1
	}
	return ratio(m.VerifiedPassed, m.Verified)
}

func ratio(a, b int) float64 {
	if b == 0 {
		return 0
	}
	return float64(a) / float64(b)
}

// RunTokens is a run's total tokens: its "total", or the sum of its parts.
func RunTokens(r *ojson.Object) float64 {
	t := r.Obj("tokens")
	if t == nil {
		return 0
	}
	if n, ok := Number(t.Val("total")); ok {
		return n
	}
	sum := 0.0
	for _, k := range []string{"input", "output", "cache_read", "cache_write"} {
		if n, ok := Number(t.Val(k)); ok {
			sum += n
		}
	}
	return sum
}

// Routing totals the runs per backend and model, sorted by runs (most first),
// then backend and model.
func Routing(runs []*ojson.Object) []*ModelStats {
	index := map[string]*ModelStats{}
	var out []*ModelStats
	for _, r := range runs {
		backend, model := ojson.Str(r.Val("backend")), ""
		if m, ok := r.Val("model").(string); ok {
			model = m
		}
		if r.Val("backend") == nil {
			continue
		}
		key := backend + "\x00" + model
		m := index[key]
		if m == nil {
			m = &ModelStats{Backend: backend, Model: model, Failures: map[string]int{}}
			index[key] = m
			out = append(out, m)
		}
		m.Runs++
		if IsDone(r) {
			m.Done++
		}
		if v, ok := r.Val("verified").(bool); ok {
			m.Verified++
			if v {
				m.VerifiedPassed++
			}
		}
		if ojson.Truthy(r.Val("fallbacks")) {
			m.Fallbacks++
		}
		if sel := r.Obj("routing").Val("selected_by"); sel == "user_backend" || sel == "user_model" {
			m.Overrides++
		}
		if s, ok := Number(r.Val("seconds")); ok {
			m.Seconds += s
		}
		m.Tokens += RunTokens(r)
		if c, ok := Number(r.Obj("tokens").Val("cost_usd")); ok {
			m.CostUSD += c
		}
		if b, ok := Number(r.Val("prompt_bytes")); ok {
			m.PromptBytes += b
		}
		for _, c := range r.Obj("evidence").List("changes") {
			if co, ok := c.(*ojson.Object); ok && !ojson.Truthy(co.Val("preexisting")) {
				m.FilesChanged++
			}
		}
		if f := Failure(r); f != "" {
			m.Failures[f]++
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Runs != out[j].Runs {
			return out[i].Runs > out[j].Runs
		}
		if out[i].Backend != out[j].Backend {
			return out[i].Backend < out[j].Backend
		}
		return out[i].Model < out[j].Model
	})
	return out
}

// FailureList is the model's failures, most common first.
func (m *ModelStats) FailureList() []Count {
	out := make([]Count, 0, len(m.Failures))
	for name, n := range m.Failures {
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

// JSON is the model's stats for `openroute stats --routing --json`.
func (m *ModelStats) JSON() *ojson.Object {
	o := ojson.NewObject()
	o.Set("backend", m.Backend)
	if m.Model != "" {
		o.Set("model", m.Model)
	} else {
		o.Set("model", nil)
	}
	o.Set("runs", m.Runs)
	o.Set("done", m.Done)
	o.Set("done_rate", roundTo(m.DoneRate(), 3))
	o.Set("verified", m.Verified)
	o.Set("verified_passed", m.VerifiedPassed)
	if m.Verified > 0 {
		o.Set("verified_rate", roundTo(m.VerifiedRate(), 3))
	} else {
		o.Set("verified_rate", nil)
	}
	o.Set("fallbacks", m.Fallbacks)
	o.Set("overrides", m.Overrides)
	n := float64(m.Runs)
	o.Set("avg_seconds", roundTo(m.Seconds/n, 1))
	o.Set("avg_tokens", int64(m.Tokens/n))
	o.Set("cost_usd", roundTo(m.CostUSD, 4))
	o.Set("avg_prompt_bytes", int64(m.PromptBytes/n))
	o.Set("avg_files_changed", roundTo(m.FilesChanged/n, 2))
	f := ojson.NewObject()
	for _, c := range m.FailureList() {
		f.Set(c.Name, c.N)
	}
	o.Set("failures", f)
	return o
}

func roundTo(x float64, n int) float64 {
	p := 1.0
	for i := 0; i < n; i++ {
		p *= 10
	}
	if x < 0 {
		return -float64(int64(-x*p+0.5)) / p
	}
	return float64(int64(x*p+0.5)) / p
}
