package cli

import (
	"fmt"
	"strings"

	"openrouting/internal/classify"
	"openrouting/internal/ojson"
	"openrouting/internal/preflight"
	"openrouting/internal/py"
	"openrouting/internal/runner"
)

// classifierResult is what the classifier did, for messages and the ledger.
type classifierResult struct {
	ran     bool
	backend string
	model   string
	outcome string // applied, uncertain, invalid, unavailable
	tier    string // the tier the run uses afterwards
	detail  string
	seconds float64
	verdict *classify.Verdict
}

func (c *classifierResult) json() *ojson.Object {
	o := ojson.NewObject()
	o.Set("backend", c.backend)
	if c.model != "" {
		o.Set("model", c.model)
	} else {
		o.Set("model", nil)
	}
	o.Set("outcome", c.outcome)
	o.Set("tier", c.tier)
	o.Set("detail", c.detail)
	o.Set("seconds", py.Round(c.seconds, 1))
	if v := c.verdict; v != nil {
		o.Set("complexity", v.Complexity)
		o.Set("risk", v.Risk)
		o.Set("confidence", v.Confidence)
		reasons := []any{}
		for _, r := range v.Reasons {
			reasons = append(reasons, r)
		}
		o.Set("reasons", reasons)
	}
	return o
}

// classifierOn says whether to ask the classifier about this preflight:
// routing.classifier.enabled and a confidence below its max_confidence.
func classifierOn(cfg *ojson.Object, pf *preflight.Result) bool {
	c := cfg.Obj("routing").Obj("classifier")
	if !ojson.Truthy(c.Val("enabled")) {
		return false
	}
	limit := 0.7
	if f, ok := ojson.Float(c.Val("max_confidence")); ok {
		limit = f
	}
	return pf.Confidence < limit
}

// classifierTarget is the backend and model the classifier runs on: the
// configured ones, else the kind's first route step at its cheap tier.
func classifierTarget(cfg *ojson.Object, kind string) (string, string) {
	c := cfg.Obj("routing").Obj("classifier")
	backend := c.Str("backend")
	if backend == "" {
		steps := cfg.Obj("kinds").Obj(kind).List("route")
		if len(steps) > 0 {
			step, _ := steps[0].(*ojson.Object)
			backend = step.Str("backend")
		}
	}
	model := ""
	if ojson.Truthy(c.Val("model")) {
		model = c.Str("model")
	} else if backend != "" {
		model = preflight.ModelFor(cfg, backend, "cheap")
	}
	return backend, model
}

func tierShift(tier string, by int) string {
	for i, t := range preflight.Tiers {
		if t == tier {
			return preflight.Tiers[max(0, min(len(preflight.Tiers)-1, i+by))]
		}
	}
	return tier
}

// runClassifier asks the classifier and returns the tier to use, with the
// deterministic tier as the fallback:
//   - unavailable (the backend did not run or answer): keep the deterministic tier
//   - invalid (not the strict JSON): ignore it, keep the deterministic tier
//   - uncertain (it says so, or its confidence is below max_confidence): one tier stronger, the safer side
//   - otherwise its tier, but never below the deterministic one for high risk
func runClassifier(cfg *ojson.Object, kind, text, cwd string, pf *preflight.Result) *classifierResult {
	backend, model := classifierTarget(cfg, kind)
	res := &classifierResult{ran: true, backend: backend, model: model, tier: pf.Tier}
	b := cfg.Obj("backends").Obj(backend)
	if b == nil {
		res.outcome, res.detail = "unavailable", fmt.Sprintf("no backend '%s'", backend)
		return res
	}
	ttl := 120
	c := cfg.Obj("routing").Obj("classifier")
	if n, ok := ojson.Float(c.Val("ttl_seconds")); ok {
		ttl = int(n)
	}
	limit := 0.7
	if f, ok := ojson.Float(c.Val("max_confidence")); ok {
		limit = f
	}
	var m *string
	if model != "" {
		m = &model
	}
	signals := append([]string{fmt.Sprintf("complexity %s, risk %s, confidence %.2f", pf.Complexity, pf.Risk, pf.Confidence)}, pf.Reasons...)
	at := runner.RunBackend(backend, b, m, "read", classify.Prompt(kind, text, signals), cwd, ttl, "")
	res.seconds = at.Seconds
	switch at.Outcome {
	case "missing", "unavailable", "timeout", "failed":
		res.outcome, res.detail = "unavailable", at.Outcome
		if at.Reason != "" {
			res.detail += ": " + at.Reason
		}
		return res
	}
	v, err := classify.Parse(at.Text)
	if err != nil {
		res.outcome, res.detail = "invalid", err.Error()
		return res
	}
	res.verdict = &v
	if v.Uncertain || v.Confidence < limit {
		res.outcome = "uncertain"
		res.tier = tierShift(pf.Tier, 1)
		res.detail = fmt.Sprintf("confidence %.2f", v.Confidence)
		return res
	}
	res.outcome = "applied"
	res.tier = v.Tier
	if pf.Risk == "high" && tierIndexOf(v.Tier) < tierIndexOf(pf.Tier) {
		res.tier = pf.Tier
		res.detail = "kept the deterministic tier: the risk is high"
	}
	return res
}

func tierIndexOf(t string) int {
	for i, x := range preflight.Tiers {
		if x == t {
			return i
		}
	}
	return -1
}

// classifierReason is the one-line summary for reasons and stderr.
func classifierReason(c *classifierResult, before string) string {
	label := c.backend
	if c.model != "" {
		label += ":" + c.model
	}
	switch c.outcome {
	case "applied":
		msg := fmt.Sprintf("classifier (%s) put it at %s", label, c.verdict.Tier)
		if c.detail != "" {
			msg += "; " + c.detail
		}
		return msg
	case "uncertain":
		return fmt.Sprintf("classifier (%s) was unsure (%s), so the tier goes from %s to the safer %s", label, c.detail, before, c.tier)
	case "invalid":
		return fmt.Sprintf("classifier (%s) gave no valid answer (%s), so it was ignored", label, firstLine(c.detail))
	}
	return fmt.Sprintf("classifier (%s) was unavailable (%s), so the deterministic route stands", label, firstLine(c.detail))
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(s, "\n")
	return s
}
