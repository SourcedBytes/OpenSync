// Package policy is the organization's guardrails for routed runs: which
// backends and models may run, a tier ceiling, a daily cost budget, which
// projects may run and which may edit files, when a person must approve,
// secret and PII filtering of prompts, an audit log and ledger retention.
//
// The policy lives in its own file (OPENROUTING_POLICY, or policy.json in the
// openroute home), not in the layered config, so a project's config cannot
// loosen it. Every run gets a decision before anything executes.
package policy

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"openrouting/internal/ojson"
)

// Env names a policy file to use instead of the default.
const Env = "OPENROUTING_POLICY"

// Tiers, cheapest first.
var Tiers = []string{"cheap", "medium", "strong", "strongest"}

// Policy is the parsed policy file.
type Policy struct {
	Source   string   `json:"-"`
	Backends []string `json:"backends"` // allowed backends; empty allows all
	Models   []string `json:"models"`   // allowed "backend:model" or "backend:*"; empty allows all
	MaxTier  string   `json:"max_tier"`
	Budget   struct {
		DailyCostUSD   float64 `json:"daily_cost_usd"`
		MaxPromptBytes int     `json:"max_prompt_bytes"`
	} `json:"budget"`
	Projects struct {
		Allow []string `json:"allow"` // project ids or root path globs; empty allows all
		Write []string `json:"write"` // projects where write-mode kinds may run; empty allows all
	} `json:"projects"`
	Approval struct {
		Write bool     `json:"write"` // write-mode runs need --approve
		Risk  []string `json:"risk"`  // preflight risk levels that need --approve
	} `json:"approval"`
	Secrets string `json:"secrets"` // off, redact or block
	PII     bool   `json:"pii"`     // also filter email addresses and phone numbers
	Audit   struct {
		Path string `json:"path"` // "" for audit.jsonl in the openroute home; "off" to disable
	} `json:"audit"`
	Retention struct {
		LedgerDays int `json:"ledger_days"`
	} `json:"retention"`
}

// Path is the policy file in effect: OPENROUTING_POLICY or home/policy.json.
func Path(home string) string {
	if p := os.Getenv(Env); p != "" {
		return p
	}
	return filepath.Join(home, "policy.json")
}

// Load reads the policy, or returns nil without one. A broken policy file is
// an error, never a silent "no policy".
func Load(home string) (*Policy, error) {
	file := Path(home)
	data, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) && os.Getenv(Env) == "" {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("policy %s: %w", file, err)
	}
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	p := &Policy{}
	if err := dec.Decode(p); err != nil {
		return nil, fmt.Errorf("policy %s: %w", file, err)
	}
	if err := p.validate(); err != nil {
		return nil, fmt.Errorf("policy %s: %w", file, err)
	}
	p.Source = file
	return p, nil
}

func (p *Policy) validate() error {
	if p.MaxTier != "" && tierIndex(p.MaxTier) < 0 {
		return fmt.Errorf("max_tier must be one of %s", strings.Join(Tiers, ", "))
	}
	switch p.Secrets {
	case "", "off", "redact", "block":
	default:
		return errors.New("secrets must be off, redact or block")
	}
	for _, m := range p.Models {
		if b, model, ok := strings.Cut(m, ":"); !ok || b == "" || model == "" {
			return fmt.Errorf("models entry %q must be backend:model or backend:*", m)
		}
	}
	for _, r := range p.Approval.Risk {
		if r != "low" && r != "medium" && r != "high" {
			return fmt.Errorf("approval.risk entry %q must be low, medium or high", r)
		}
	}
	if p.Budget.DailyCostUSD < 0 || p.Budget.MaxPromptBytes < 0 || p.Retention.LedgerDays < 0 {
		return errors.New("budget and retention values cannot be negative")
	}
	return nil
}

func tierIndex(t string) int {
	for i, x := range Tiers {
		if x == t {
			return i
		}
	}
	return -1
}

// Tighten applies the policy's ceilings to the run config: routing.max_tier
// becomes the stricter of the two.
func (p *Policy) Tighten(cfg *ojson.Object) {
	if p == nil || p.MaxTier == "" {
		return
	}
	routing := cfg.Obj("routing")
	if routing == nil {
		routing = ojson.NewObject()
		cfg.Set("routing", routing)
	}
	cur := routing.Str("max_tier")
	if cur == "" || tierIndex(cur) > tierIndex(p.MaxTier) {
		routing.Set("max_tier", p.MaxTier)
	}
}

// BackendAllowed says whether backend may run at all.
func (p *Policy) BackendAllowed(backend string) bool {
	return p == nil || len(p.Backends) == 0 || contains(p.Backends, backend)
}

// ModelAllowed says whether backend may run model ("" is its default model).
func (p *Policy) ModelAllowed(backend, model string) bool {
	if p == nil || len(p.Models) == 0 {
		return true
	}
	for _, m := range p.Models {
		b, mm, _ := strings.Cut(m, ":")
		if b == backend && (mm == "*" || mm == model || (model == "" && mm == "default")) {
			return true
		}
	}
	return false
}

// StepAllowed is "" when a route step may run, else why not.
func (p *Policy) StepAllowed(backend, model string) string {
	if !p.BackendAllowed(backend) {
		return fmt.Sprintf("backend %s is not in the policy's backends", backend)
	}
	if !p.ModelAllowed(backend, model) {
		label := model
		if label == "" {
			label = "its default model"
		}
		return fmt.Sprintf("%s with %s is not in the policy's models", backend, label)
	}
	return ""
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// matchProject: a project id, or a glob on the project root (forward slashes).
func matchProject(patterns []string, id, root string) bool {
	root = filepath.ToSlash(root)
	for _, pat := range patterns {
		if pat == id {
			return true
		}
		if ok, _ := path.Match(filepath.ToSlash(pat), root); ok {
			return true
		}
	}
	return false
}

// Request is what a run is about to do.
type Request struct {
	Project, Root, Kind, Mode string
	Risk                      string // preflight risk, "" without preflight
	Route                     []*ojson.Object
	PromptBytes               int
	SpentTodayUSD             float64
	Approved                  bool
}

// Decision is the policy's answer before execution.
type Decision struct {
	Allowed bool
	Route   []*ojson.Object // the steps that may run
	Denied  []string        // why the run may not go ahead
	Dropped []string        // route steps removed, with why
	Needs   string          // the approval it lacks, if that is what stops it
}

// Decide checks a request. Disallowed route steps are dropped; the run is
// denied when none is left, or for a project, budget or approval rule.
func (p *Policy) Decide(r Request) Decision {
	d := Decision{Allowed: true}
	if p == nil {
		d.Route = r.Route
		return d
	}
	deny := func(msg string, args ...any) {
		d.Allowed = false
		d.Denied = append(d.Denied, fmt.Sprintf(msg, args...))
	}
	if len(p.Projects.Allow) > 0 && !matchProject(p.Projects.Allow, r.Project, r.Root) {
		deny("project %s is not in the policy's projects.allow", r.Project)
	}
	if r.Mode == "write" && len(p.Projects.Write) > 0 && !matchProject(p.Projects.Write, r.Project, r.Root) {
		deny("project %s may not run kinds that edit files (projects.write)", r.Project)
	}
	if p.Budget.MaxPromptBytes > 0 && r.PromptBytes > p.Budget.MaxPromptBytes {
		deny("the prompt is %d bytes, over the policy's %d", r.PromptBytes, p.Budget.MaxPromptBytes)
	}
	if p.Budget.DailyCostUSD > 0 && r.SpentTodayUSD >= p.Budget.DailyCostUSD {
		deny("today's runs cost $%.2f, at or over the policy's daily budget of $%.2f", r.SpentTodayUSD, p.Budget.DailyCostUSD)
	}
	for _, s := range r.Route {
		backend, model := s.Str("backend"), ""
		if ojson.Truthy(s.Val("model")) {
			model = s.Str("model")
		}
		if why := p.StepAllowed(backend, model); why != "" {
			d.Dropped = append(d.Dropped, why)
			continue
		}
		d.Route = append(d.Route, s)
	}
	if len(r.Route) > 0 && len(d.Route) == 0 {
		deny("no step of the route is allowed: %s", strings.Join(d.Dropped, "; "))
	}
	if d.Allowed && !r.Approved {
		switch {
		case p.Approval.Write && r.Mode == "write":
			d.Needs = "this kind edits files"
		case r.Risk != "" && contains(p.Approval.Risk, r.Risk):
			d.Needs = "preflight rates the risk " + r.Risk
		}
		if d.Needs != "" {
			deny("a person must approve this run (%s): run it again with --approve", d.Needs)
		}
	}
	return d
}

type secretPattern struct {
	name string
	re   *regexp.Regexp
}

var secretPatterns = []secretPattern{
	{"private key", regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z ]*PRIVATE KEY-----`)},
	{"AWS access key", regexp.MustCompile(`\b(AKIA|ASIA)[0-9A-Z]{16}\b`)},
	{"GitHub token", regexp.MustCompile(`\b(gh[pousr]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{60,})\b`)},
	{"Slack token", regexp.MustCompile(`\bxox[abprs]-[A-Za-z0-9-]{10,}\b`)},
	{"API key", regexp.MustCompile(`\bsk-(ant-|proj-)?[A-Za-z0-9_-]{20,}\b`)},
	{"Google API key", regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}\b`)},
	{"password assignment", regexp.MustCompile(`(?i)\b(password|passwd|secret|api_key|apikey|token)\s*[:=]\s*["']?[^\s"']{6,}`)},
}

var piiPatterns = []secretPattern{
	{"email address", regexp.MustCompile(`\b[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}\b`)},
	{"phone number", regexp.MustCompile(`\+?\b\d{1,3}[ .-]?\(?\d{3}\)?[ .-]?\d{3}[ .-]?\d{4}\b`)},
}

// Filter finds secrets (and PII when the policy asks) in text and replaces
// each with [REDACTED name]. It returns the filtered text and what it found.
func (p *Policy) Filter(text string) (string, []string) {
	if p == nil || p.Secrets == "" || p.Secrets == "off" {
		return text, nil
	}
	patterns := secretPatterns
	if p.PII {
		patterns = append(append([]secretPattern{}, secretPatterns...), piiPatterns...)
	}
	counts := map[string]int{}
	for _, sp := range patterns {
		text = sp.re.ReplaceAllStringFunc(text, func(string) string {
			counts[sp.name]++
			return "[REDACTED " + sp.name + "]"
		})
	}
	var found []string
	for name, n := range counts {
		found = append(found, fmt.Sprintf("%s x%d", name, n))
	}
	sort.Strings(found)
	return text, found
}

// AuditPath is where decisions are logged, or "" when the audit log is off.
func (p *Policy) AuditPath(home string) string {
	if p == nil || p.Audit.Path == "off" {
		return ""
	}
	if p.Audit.Path != "" {
		return p.Audit.Path
	}
	return filepath.Join(home, "audit.jsonl")
}

// Record appends one audit line. The prompt is never logged.
func (p *Policy) Record(home string, entry *ojson.Object) error {
	file := p.AuditPath(home)
	if file == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(ojson.Marshal(entry) + "\n")
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// Prune drops ledger lines older than the retention period from file. It
// rewrites the file only when its first line is past the cutoff, so it is
// cheap to call after every run.
func (p *Policy) Prune(file string, now time.Time) (int, error) {
	if p == nil || p.Retention.LedgerDays <= 0 {
		return 0, nil
	}
	data, err := os.ReadFile(file)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return 0, nil
		}
		return 0, err
	}
	cutoff := now.AddDate(0, 0, -p.Retention.LedgerDays).Format("2006-01-02T15:04:05")
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	old := func(line string) bool {
		v, err := ojson.Decode([]byte(line))
		o, ok := v.(*ojson.Object)
		if err != nil || !ok {
			return false
		}
		t := o.Str("time")
		return t != "" && t < cutoff
	}
	if len(lines) == 0 || !old(lines[0]) {
		return 0, nil
	}
	var keep []string
	for _, l := range lines {
		if strings.TrimSpace(l) != "" && !old(l) {
			keep = append(keep, l)
		}
	}
	dropped := len(lines) - len(keep)
	text := strings.Join(keep, "\n")
	if text != "" {
		text += "\n"
	}
	tmp := file + ".tmp"
	if err := os.WriteFile(tmp, []byte(text), 0o644); err != nil {
		return 0, err
	}
	return dropped, os.Rename(tmp, file)
}
