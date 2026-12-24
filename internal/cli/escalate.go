package cli

import (
	"fmt"
	"strings"
	"time"

	"openrouting/internal/ojson"
	"openrouting/internal/preflight"
	"openrouting/internal/runner"
	"openrouting/internal/sh"
	"openrouting/internal/verify"
)

// Escalation policies, weakest first.
const (
	PolicyStop                  = "stop"
	PolicySameModel             = "same_model"
	PolicySameModelThenEscalate = "same_model_then_escalate"
	PolicyStrongerModel         = "stronger_model"
	PolicyStrongestModel        = "strongest_model"
)

var policyRank = map[string]int{PolicyStop: 0, PolicySameModel: 1, PolicySameModelThenEscalate: 2,
	PolicyStrongerModel: 3, PolicyStrongestModel: 4}

// Limits on what the next attempt is shown of the failed one.
const (
	escalateSummaryBytes = 3000
	escalateDiffBytes    = 12000
	escalateOutputBytes  = 2000
)

// escalationSettings is routing.escalation; enabled is false when it is off.
type escalationSettings struct {
	enabled     bool
	maxAttempts int
	onVerify    string
	onSecurity  string
	onTest      string
}

func escalationConfig(cfg *ojson.Object) escalationSettings {
	e := cfg.Obj("routing").Obj("escalation")
	s := escalationSettings{maxAttempts: 2, onVerify: PolicyStrongerModel, onSecurity: PolicyStrongestModel,
		onTest: PolicySameModelThenEscalate}
	if e == nil {
		return s
	}
	s.enabled = ojson.Truthy(e.Val("enabled"))
	if n, ok := ojson.Float(e.Val("max_attempts")); ok {
		s.maxAttempts = int(n)
	}
	for key, dst := range map[string]*string{"on_verification_failure": &s.onVerify,
		"on_security_failure": &s.onSecurity, "on_test_failure": &s.onTest} {
		if v := e.Str(key); v != "" {
			*dst = v
		}
	}
	return s
}

var securityMarks = []string{"security", "semgrep", "gosec", "bandit", "audit", "snyk", "trivy", "secret"}
var testMarks = []string{"test", "pytest", "vitest", "jest", "mocha", "rspec", "ctest"}

func marked(s string, marks []string) bool {
	low := strings.ToLower(s)
	for _, m := range marks {
		if strings.Contains(low, m) {
			return true
		}
	}
	return false
}

// failureKind sorts a failed check: security, test, or other verification.
func failureKind(r verify.Result) string {
	switch text := r.Suite + " " + r.Command; {
	case marked(text, securityMarks):
		return "security"
	case marked(text, testMarks):
		return "test"
	}
	return "verification"
}

// policyFor is the strongest policy among the failed checks' kinds.
func policyFor(s escalationSettings, failed []verify.Result) (string, string) {
	policy, kind := "", ""
	for _, r := range failed {
		k := failureKind(r)
		p := map[string]string{"security": s.onSecurity, "test": s.onTest, "verification": s.onVerify}[k]
		if policy == "" || policyRank[p] > policyRank[policy] {
			policy, kind = p, k
		}
	}
	return policy, kind
}

// tierOfModel finds the tier routing.models gives model for backend, or "".
func tierOfModel(cfg *ojson.Object, backend, model string) string {
	found := ""
	for _, t := range preflight.Tiers {
		if model != "" && preflight.ModelFor(cfg, backend, t) == model && found == "" {
			found = t
		}
	}
	return found
}

func tierStep(tier string, by int) string {
	for i, t := range preflight.Tiers {
		if t == tier {
			j := min(len(preflight.Tiers)-1, i+by)
			return preflight.Tiers[j]
		}
	}
	return tier
}

// escalation is one escalation step, for the ledger.
type escalation struct {
	from, to, policy, kind, tier string
}

func (e escalation) json() *ojson.Object {
	o := ojson.NewObject()
	o.Set("from", e.from)
	o.Set("to", e.to)
	o.Set("failed", e.kind)
	o.Set("policy", e.policy)
	if e.tier != "" {
		o.Set("tier", e.tier)
	} else {
		o.Set("tier", nil)
	}
	return o
}

func stepLabel(backend string, model *string) string {
	if model != nil && *model != "" {
		return backend + ":" + *model
	}
	return backend
}

// nextStep picks the step after a failed verification, or ok=false (with why)
// when the policy says stop or there is no stronger model to go to. round is
// the number of escalations so far.
func nextStep(cfg *ojson.Object, s escalationSettings, last *runner.Attempt, report *verify.Report, tier string,
	round int) (*ojson.Object, escalation, string, bool) {
	policy, kind := policyFor(s, report.Failed())
	model := ""
	if last.Model != nil {
		model = *last.Model
	}
	e := escalation{from: stepLabel(last.Backend, last.Model), policy: policy, kind: kind}
	if t := tierOfModel(cfg, last.Backend, model); t != "" {
		tier = t
	}
	if tier == "" {
		tier = "medium"
	}
	if policy == PolicySameModelThenEscalate {
		policy = PolicySameModel
		if round > 0 {
			policy = PolicyStrongerModel
		}
	}
	next := model
	switch policy {
	case PolicyStop, "":
		return nil, e, "routing.escalation says stop for a " + kind + " failure", false
	case PolicySameModel:
	case PolicyStrongerModel, PolicyStrongestModel:
		target := tierStep(tier, 1)
		if policy == PolicyStrongestModel {
			target = "strongest"
		}
		if capped, ok := capTier(cfg, target); ok {
			target = capped
		}
		next = preflight.ModelFor(cfg, last.Backend, target)
		if next == "" || next == model {
			return nil, e, fmt.Sprintf("no stronger model than %s for %s in routing.models", e.from, last.Backend), false
		}
		e.tier = target
	}
	step := ojson.NewObject()
	step.Set("backend", last.Backend)
	if next != "" {
		step.Set("model", next)
	} else {
		step.Set("model", nil)
	}
	var m *string
	if next != "" {
		m = &next
	}
	e.to = stepLabel(last.Backend, m)
	return step, e, "", true
}

func tailBytes(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return "[...]\n" + s[len(s)-n:]
}

// escalationPrompt is the original prompt plus what the next model needs from
// the failed attempt: its summary, the failed checks' output, the diff and
// the changed files. Not the conversation.
func escalationPrompt(prompt string, last *runner.Attempt, report *verify.Report, root string, write bool) string {
	var b strings.Builder
	b.WriteString(strings.TrimRight(prompt, "\n"))
	b.WriteString("\n\n## Previous attempt (failed verification)\n\n")
	fmt.Fprintf(&b, "A previous agent (%s) reported DONE, but the verification checks below failed. ", stepLabel(last.Backend, last.Model))
	if write {
		b.WriteString("Its changes are still in the working tree. Find and fix the cause; keep what is right and do not start over.\n")
	} else {
		b.WriteString("Do the task again and make sure these checks would pass.\n")
	}
	if sum := tailBytes(last.Text, escalateSummaryBytes); sum != "" {
		b.WriteString("\n### Its final report\n\n```text\n" + sum + "\n```\n")
	}
	b.WriteString("\n### Failed checks\n")
	for _, r := range report.Failed() {
		exit := "no exit code"
		if r.Exit != nil {
			exit = fmt.Sprintf("exit %d", *r.Exit)
		}
		if r.TimedOut {
			exit = "timed out"
		}
		fmt.Fprintf(&b, "\n[%s] `%s` (%s)\n", r.Suite, r.Command, exit)
		if out := tailBytes(r.Output, escalateOutputBytes); out != "" {
			b.WriteString("```text\n" + out + "\n```\n")
		}
	}
	if write {
		if d, err := sh.Run([]string{"git", "diff", "HEAD"}, root, nil, 30*time.Second); err == nil && d.RC == 0 && strings.TrimSpace(d.Stdout) != "" {
			diff := d.Stdout
			if len(diff) > escalateDiffBytes {
				diff = diff[:escalateDiffBytes] + "\n[... diff cut at " + fmt.Sprint(escalateDiffBytes) + " bytes]"
			}
			b.WriteString("\n### Diff so far\n\n```diff\n" + strings.TrimRight(diff, "\n") + "\n```\n")
		}
		if len(report.Changed) > 0 {
			b.WriteString("\n### Files changed\n\n")
			for _, c := range report.Changed {
				fmt.Fprintf(&b, "- %s %s\n", c.Status, c.Path)
			}
		}
	}
	return b.String()
}
