package cli

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"openrouting/internal/config"
	"openrouting/internal/ledger"
	"openrouting/internal/ojson"
	"openrouting/internal/policy"
	"openrouting/internal/projects"
	"openrouting/internal/runner"
)

// ExitPolicy is the exit code of a run the policy did not allow.
const ExitPolicy = runner.ExitPolicy

// spentToday is the cost of today's runs in every project, from the ledgers.
func spentToday(now time.Time) float64 {
	day := now.Format("2006-01-02")
	paths, _, _ := ledgerPaths("", true)
	total := 0.0
	for _, r := range ledger.Load(paths) {
		if strings.HasPrefix(r.Str("time"), day) {
			if c, ok := ledger.Number(r.Obj("tokens").Val("cost_usd")); ok {
				total += c
			}
		}
	}
	return total
}

// policyGate decides a run before it executes, filters the prompt and
// writes the audit line. It returns the route and prompt to use, the
// ledger's "policy" record, and ok=false when the run must not go ahead.
func policyGate(pol *policy.Policy, a runArgs, project *projects.Project, mode, risk, prompt string,
	route []*ojson.Object) ([]*ojson.Object, string, *ojson.Object, bool) {
	if pol == nil {
		return route, prompt, nil, true
	}
	filtered, found := pol.Filter(prompt)
	req := policy.Request{Project: project.ID, Root: project.Root, Kind: a.kind, Mode: mode, Risk: risk,
		Route: route, PromptBytes: len(filtered), Approved: a.approve}
	if pol.Budget.DailyCostUSD > 0 {
		req.SpentTodayUSD = spentToday(time.Now())
	}
	d := pol.Decide(req)
	if len(found) > 0 && pol.Secrets == "block" {
		d.Allowed = false
		d.Denied = append(d.Denied, "the prompt contains secrets ("+strings.Join(found, ", ")+") and the policy blocks them")
	}
	rec := ojson.NewObject()
	rec.Set("source", pol.Source)
	rec.Set("allowed", d.Allowed)
	rec.Set("approved", a.approve)
	rec.Set("denied", anyList(d.Denied))
	rec.Set("dropped", anyList(d.Dropped))
	rec.Set("redacted", anyList(found))

	audit := ojson.NewObject()
	audit.Set("time", time.Now().Format("2006-01-02T15:04:05"))
	audit.Set("project", project.ID)
	audit.Set("kind", a.kind)
	audit.Set("mode", mode)
	if risk != "" {
		audit.Set("risk", risk)
	} else {
		audit.Set("risk", nil)
	}
	audit.Set("route", routingEntry(a, d.Route).Val("route"))
	audit.Set("decision", map[bool]string{true: "allow", false: "deny"}[d.Allowed])
	audit.Set("approved", a.approve)
	audit.Set("denied", anyList(d.Denied))
	audit.Set("dropped", anyList(d.Dropped))
	audit.Set("redacted", anyList(found))
	audit.Set("dry_run", a.dryRun)
	if err := pol.Record(config.Home(), audit); err != nil {
		errf("could not write the audit log: %v", err)
		if d.Allowed {
			errf("policy: refusing to run without an audit record")
			return nil, "", rec, false
		}
	}
	for _, why := range d.Dropped {
		errf("policy: skipping a route step: %s", why)
	}
	if len(found) > 0 && pol.Secrets != "block" {
		errf("policy: redacted from the prompt: %s", strings.Join(found, ", "))
	}
	if !d.Allowed {
		for _, why := range d.Denied {
			errf("policy: %s", why)
		}
		return nil, "", rec, false
	}
	return d.Route, filtered, rec, true
}

func anyList(xs []string) []any {
	out := []any{}
	for _, x := range xs {
		out = append(out, x)
	}
	return out
}

func (a *app) policyCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "policy",
		Short: "show the organization policy that guards routed runs",
		Long: "The policy file (" + policy.Env + ", or policy.json in the openroute home) limits which backends\n" +
			"and models run, the model tier, the daily cost, which projects may run and edit files, when a\n" +
			"person must approve (--approve), secret and PII filtering, the audit log and ledger retention.\n" +
			"A project's config cannot loosen it.",
	}
	show := &cobra.Command{
		Use: "show", Short: "print the policy in effect and where it comes from", Args: noArgs,
		RunE: func(c *cobra.Command, args []string) error {
			return a.do(func() (int, error) {
				pol, err := policy.Load(config.Home())
				if err != nil {
					errf("%v", err)
					return 2, nil
				}
				if pol == nil {
					out("no policy (%s does not exist): every run is allowed", policy.Path(config.Home()))
					return 0, nil
				}
				b, _ := json.MarshalIndent(pol, "", "  ")
				out("# %s\n%s", pol.Source, b)
				if p := pol.AuditPath(config.Home()); p != "" {
					out("# audit log: %s", p)
				}
				return 0, nil
			})
		},
	}
	cmd.AddCommand(show)
	return cmd
}

// policyDoctorLine is the doctor's line about the policy.
func policyDoctorLine() string {
	pol, err := policy.Load(config.Home())
	switch {
	case err != nil:
		return "policy: BROKEN, runs are refused: " + err.Error()
	case pol == nil:
		return "policy: none"
	}
	return "policy: " + pol.Source
}
