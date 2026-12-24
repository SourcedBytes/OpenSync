package cli

import (
	"openrouting/internal/ojson"
	"openrouting/internal/policy"
	"openrouting/internal/preflight"
	"openrouting/internal/projects"
)

// routeDecision is the route a run takes and how it was chosen.
type routeDecision struct {
	route  []*ojson.Object // what runs
	static []*ojson.Object // the configured route, before preflight changed any model
	pf     *preflight.Result
	tier   string // the tier used, after routing.max_tier
	why    []string
	cls    *classifierResult
}

// preflightOn says whether dynamic routing applies to this run: never with
// --backend or --model, else --preflight / --no-preflight, else the config.
func preflightOn(a runArgs, cfg *ojson.Object) bool {
	if (a.backend != nil && *a.backend != "") || (a.model != nil && *a.model != "") {
		return false
	}
	if a.preflight != nil {
		return *a.preflight
	}
	return ojson.Truthy(cfg.Obj("routing").Obj("preflight").Val("enabled"))
}

// capTier lowers tier to routing.max_tier, the cost ceiling, when one is set.
func capTier(cfg *ojson.Object, tier string) (string, bool) {
	limit := cfg.Obj("routing").Str("max_tier")
	if limit == "" {
		return tier, false
	}
	idx := map[string]int{}
	for i, t := range preflight.Tiers {
		idx[t] = i
	}
	if li, ok := idx[limit]; ok && idx[tier] > li {
		return limit, true
	}
	return tier, false
}

// decideRoute keeps the configured route (its backends, order and fallback)
// and, when dynamic routing is on, swaps each step's model for the one
// routing.models gives its backend at the preflight tier. A step whose
// backend has no model for the tier keeps its own model.
func decideRoute(a runArgs, project *projects.Project, cfg *ojson.Object, cwd, text string, route []*ojson.Object,
	pol *policy.Policy) routeDecision {
	d := routeDecision{route: route, static: route}
	if !preflightOn(a, cfg) {
		return d
	}
	pf := preflightFor(project, cfg, cwd, a.kind, text)
	d.pf = &pf
	d.tier = pf.Tier
	if classifierOn(cfg, &pf) {
		if b, m := classifierTarget(cfg, a.kind); pol.StepAllowed(b, m) != "" {
			d.cls = &classifierResult{ran: false, backend: b, model: m, outcome: "unavailable", tier: pf.Tier,
				detail: "the policy does not allow it: " + pol.StepAllowed(b, m)}
		} else {
			d.cls = runClassifier(cfg, a.kind, text, cwd, &pf)
		}
		msg := classifierReason(d.cls, pf.Tier)
		errf("%s", msg)
		d.why = append(d.why, msg)
		d.tier = d.cls.tier
	}
	if capped, ok := capTier(cfg, d.tier); ok {
		d.why = append(d.why, "tier capped at "+capped+" by routing.max_tier")
		d.tier = capped
	}
	d.route = make([]*ojson.Object, 0, len(route))
	for _, s := range route {
		step := ojson.Clone(s).(*ojson.Object)
		if m := preflight.ModelFor(cfg, step.Str("backend"), d.tier); m != "" {
			step.Set("model", m)
		}
		d.route = append(d.route, step)
	}
	errf("preflight: complexity %s, risk %s -> %s tier (confidence %.2f): %s", pf.Complexity, pf.Risk, d.tier, pf.Confidence,
		routeString(d.route))
	return d
}

// entry is the ledger's "routing" record for the decision.
func (d routeDecision) entry(a runArgs) *ojson.Object {
	o := routingEntry(a, d.route)
	if d.pf == nil {
		return o
	}
	o.Set("selected_by", "preflight")
	if d.cls != nil {
		if d.cls.outcome == "applied" || d.cls.outcome == "uncertain" {
			o.Set("selected_by", "classifier")
		}
		o.Set("classifier", d.cls.json())
	}
	o.Set("complexity", d.pf.Complexity)
	o.Set("risk", d.pf.Risk)
	o.Set("tier", d.tier)
	o.Set("confidence", d.pf.Confidence)
	reasons := []any{}
	for _, r := range append(append([]string{}, d.pf.Reasons...), d.why...) {
		reasons = append(reasons, r)
	}
	o.Set("reasons", reasons)
	o.Set("static_route", routingEntry(a, d.static).Val("route"))
	if g := d.pf.Signals.Graph; g != nil {
		gr := ojson.NewObject()
		gr.Set("fresh", g.Fresh)
		gr.Set("commit", g.Commit)
		gr.Set("built", g.Built)
		if g.Stale != "" {
			gr.Set("stale", g.Stale)
		}
		gr.Set("files", g.Files)
		gr.Set("packages", g.Packages)
		gr.Set("max_depth", g.MaxDepth)
		o.Set("graph", gr)
	}
	return o
}
