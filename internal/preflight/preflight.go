// Package preflight sizes a task before any model sees it, from evidence
// that is already on disk: the brief, the files it names, the working tree's
// diff, the project's tests and its run history. It calls no model and
// changes nothing. The result (complexity, risk, a model tier, the
// verification suites to run, a confidence and the reasons) feeds routing.
package preflight

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"openrouting/internal/evidence"
	"openrouting/internal/graph"
	"openrouting/internal/ledger"
	"openrouting/internal/ojson"
	"openrouting/internal/semantic"
	"openrouting/internal/verify"
)

// Levels and tiers, lowest first (the same words as the eval dataset).
var (
	Levels = []string{"low", "medium", "high"}
	Tiers  = []string{"cheap", "medium", "strong", "strongest"}
)

// Input is what preflight looks at.
type Input struct {
	Cfg   *ojson.Object
	Kind  string
	Brief string
	Root  string          // the project root; "" skips file and git signals
	Runs  []*ojson.Object // the project's ledger, for its history
	Graph *GraphSignals   // given graph signals; nil reads the repo's graph when UseGraph
	// Similar are labelled briefs like this one, from the semantic index.
	Similar []semantic.Neighbour
	// UseGraph reads graphify-out/graph.json at Root, if there is one (it is never built here).
	UseGraph bool
}

// GraphSignals is structured code-graph evidence; see package graph.
type GraphSignals = graph.Signals

// Signals is the raw evidence behind a Result.
type Signals struct {
	BriefBytes      int           `json:"brief_bytes"`
	ReferencedFiles []string      `json:"referenced_files"`
	MissingFiles    []string      `json:"missing_files"`
	Packages        []string      `json:"packages"`
	DiffFiles       int           `json:"diff_files"`
	DiffLines       int           `json:"diff_lines"`
	GitOK           bool          `json:"git_ok"`
	SecurityHits    []string      `json:"security_hits"`
	DestructiveHits []string      `json:"destructive_hits"`
	BroadHits       []string      `json:"broad_hits"`
	SmallHits       []string      `json:"small_hits"`
	TestsNearby     bool          `json:"tests_nearby"`
	VerifySuites    []string      `json:"verify_suites"`
	HistoryRuns     int           `json:"history_runs"`
	HistoryFailRate float64       `json:"history_fail_rate"`
	ReferencedBytes int64         `json:"referenced_bytes"`
	Mode            string        `json:"mode"`
	Graph           *GraphSignals `json:"graph,omitempty"`
}

// Result is the preflight's verdict.
type Result struct {
	Kind               string   `json:"kind"`
	Complexity         string   `json:"complexity"`
	Risk               string   `json:"risk"`
	Tier               string   `json:"tier"`
	RecommendedBackend string   `json:"recommended_backend"`
	RecommendedModel   string   `json:"recommended_model"`
	Confidence         float64  `json:"confidence"`
	EstimatedTokens    int      `json:"estimated_tokens"`
	Verification       []string `json:"verification"`
	Reasons            []string `json:"reasons"`
	// Similar are the labelled briefs the semantic index found; a hint only.
	Similar []semantic.Neighbour `json:"similar"`
	Signals Signals              `json:"signals"`
}

var (
	pathRE = regexp.MustCompile("(?:^|[\\s`'\"(\\[,])((?:[A-Za-z0-9_.@\\-]+[/\\\\])*[A-Za-z0-9_@\\-]+\\.[A-Za-z0-9]{1,8}|(?:[A-Za-z0-9_.@\\-]+[/\\\\])+[A-Za-z0-9_.@\\-]*)(?::\\d+(?:-\\d+)?)?")

	securityWords = []string{"auth", "login", "password", "passwd", "secret", "token", "credential", "crypto",
		"encrypt", "decrypt", "hash", "oauth", "session", "permission", "privilege", "sudo", "api key", "apikey",
		"payment", "billing", "csrf", "xss", "injection", "sanitiz", "certificate", "tls", "ssh key", "jwt", "rbac"}
	destructiveWords = []string{"delete", "drop table", "drop column", "truncate", "migrate", "migration",
		"rm -rf", "force push", "rewrite history", "purge", "wipe", "data loss", "schema change"}
	broadWords = []string{"refactor", "architecture", "redesign", "rewrite", "across the codebase", "everywhere",
		"all packages", "cross-cutting", "migrate", "overhaul", "concurrency", "race condition", "deadlock",
		"performance", "distributed", "protocol"}
	smallWords = []string{"typo", "rename", "comment", "readme", "docstring", "spelling", "wording", "bump version",
		"log message", "one-line", "one line"}
	testPatterns = []string{"_test.go", ".test.ts", ".test.tsx", ".test.js", ".spec.ts", ".spec.js", "_test.py"}
)

func hits(text string, words []string) []string {
	low := strings.ToLower(text)
	var out []string
	for _, w := range words {
		if strings.Contains(low, w) {
			out = append(out, w)
		}
	}
	return out
}

// Paths finds file and folder paths in the brief, in order, without repeats.
// A path needs a file extension or a slash.
func Paths(brief string) []string {
	seen := map[string]bool{}
	var out []string
	for _, m := range pathRE.FindAllStringSubmatch(brief, -1) {
		p := strings.TrimRight(strings.ReplaceAll(m[1], `\`, "/"), ".")
		if p == "" || strings.Contains(p, "://") || strings.HasPrefix(p, "//") || seen[p] {
			continue
		}
		// "e.g", "i.e", versions like "v1.2" and bare numbers are not paths.
		if !strings.Contains(p, "/") {
			ext := filepath.Ext(p)
			if len(ext) < 2 || isDigits(ext[1:]) || len(p) <= 4 {
				continue
			}
		}
		seen[p] = true
		out = append(out, p)
	}
	return out
}

func isDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}

// Gather collects the signals.
func Gather(in Input) Signals {
	s := Signals{BriefBytes: len(in.Brief), ReferencedFiles: []string{}, MissingFiles: []string{}, Packages: []string{},
		SecurityHits: []string{}, DestructiveHits: []string{}, BroadHits: []string{}, SmallHits: []string{}, VerifySuites: []string{}}
	kind := in.Cfg.Obj("kinds").Obj(in.Kind)
	s.Mode = kind.Str("mode")
	pkgs := map[string]bool{}
	if in.Root != "" {
		for _, p := range Paths(in.Brief) {
			full := filepath.Join(in.Root, filepath.FromSlash(p))
			info, err := os.Stat(full)
			if err != nil {
				s.MissingFiles = append(s.MissingFiles, p)
				continue
			}
			s.ReferencedFiles = append(s.ReferencedFiles, p)
			dir := p
			if !info.IsDir() {
				dir = filepath.ToSlash(filepath.Dir(p))
				s.ReferencedBytes += info.Size()
			}
			pkgs[strings.TrimSuffix(dir, "/")] = true
			if hasTests(filepath.Join(in.Root, filepath.FromSlash(dir))) {
				s.TestsNearby = true
			}
		}
		changes, ok := evidence.Changes(in.Root, nil)
		s.GitOK = ok
		for _, c := range changes {
			s.DiffFiles++
			if c.Added != nil {
				s.DiffLines += *c.Added
			}
			if c.Removed != nil {
				s.DiffLines += *c.Removed
			}
		}
	}
	for p := range pkgs {
		s.Packages = append(s.Packages, p)
	}
	sort.Strings(s.Packages)
	pathText := strings.Join(s.ReferencedFiles, " ")
	s.SecurityHits = append(s.SecurityHits, hits(in.Brief+" "+pathText, securityWords)...)
	s.DestructiveHits = append(s.DestructiveHits, hits(in.Brief, destructiveWords)...)
	s.BroadHits = append(s.BroadHits, hits(in.Brief, broadWords)...)
	s.SmallHits = append(s.SmallHits, hits(in.Brief, smallWords)...)
	s.VerifySuites = append(s.VerifySuites, verify.KindSuites(in.Cfg, kind)...)
	done := 0
	for _, r := range in.Runs {
		if ojson.Str(r.Val("kind")) != in.Kind {
			continue
		}
		s.HistoryRuns++
		if ledger.IsDone(r) {
			done++
		}
	}
	if s.HistoryRuns > 0 {
		s.HistoryFailRate = math.Round(1000*(1-float64(done)/float64(s.HistoryRuns))) / 1000
	}
	s.Graph = in.Graph
	if s.Graph == nil && in.UseGraph && in.Root != "" {
		if g, ok, err := graph.ForBrief(in.Root, in.Brief, s.ReferencedFiles); ok && err == nil {
			s.Graph = &g
		}
	}
	return s
}

func hasTests(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		name := strings.ToLower(e.Name())
		if strings.HasPrefix(name, "test_") && strings.HasSuffix(name, ".py") {
			return true
		}
		for _, p := range testPatterns {
			if strings.HasSuffix(name, p) {
				return true
			}
		}
	}
	return false
}

// Assess scores the signals into a Result.
func Assess(in Input) Result {
	s := Gather(in)
	r := Result{Kind: in.Kind, Signals: s, Reasons: []string{}, Verification: []string{}}
	cx, rk := 0, 0
	reason := func(msg string, args ...any) { r.Reasons = append(r.Reasons, fmt.Sprintf(msg, args...)) }

	switch n := len(s.ReferencedFiles); {
	case n >= 6:
		cx += 2
		reason("names %d existing files", n)
	case n >= 3:
		cx++
		reason("names %d existing files", n)
	}
	switch n := len(s.Packages); {
	case n >= 4:
		cx += 2
		reason("crosses %d packages", n)
	case n >= 2:
		cx++
		reason("crosses %d packages", n)
	}
	switch {
	case s.DiffLines > 1000:
		cx += 2
		reason("the working tree already has %d changed lines", s.DiffLines)
	case s.DiffLines > 300:
		cx++
		reason("the working tree already has %d changed lines", s.DiffLines)
	}
	if len(s.BroadHits) > 0 {
		cx += 2
		reason("asks for broad work (%s)", strings.Join(s.BroadHits, ", "))
	}
	if len(s.SmallHits) > 0 && len(s.BroadHits) == 0 {
		cx--
		reason("reads as a small change (%s)", strings.Join(s.SmallHits, ", "))
	}
	if s.BriefBytes > 4000 {
		cx++
		reason("the brief is long (%d bytes)", s.BriefBytes)
	}
	if g := s.Graph; g != nil && g.Fresh {
		switch {
		case g.MaxDepth >= 4 || g.Packages >= 4:
			cx += 2
			reason("graph: %d packages, dependency depth %d", g.Packages, g.MaxDepth)
		case g.MaxDepth >= 2 || g.Packages >= 2 || g.Relationships >= 20:
			cx++
			reason("graph: %d related nodes across %d packages", g.Relationships, g.Packages)
		}
	} else if g != nil && !g.Fresh {
		reason("the graph was not used: %s", g.Stale)
	}

	if len(s.SecurityHits) > 0 {
		rk += 2
		reason("touches security-sensitive code (%s)", strings.Join(s.SecurityHits, ", "))
	}
	if len(s.DestructiveHits) > 0 {
		rk += 2
		reason("could lose data (%s)", strings.Join(s.DestructiveHits, ", "))
	}
	if s.Mode == "write" {
		rk++
		if !s.TestsNearby && len(s.VerifySuites) == 0 {
			rk++
			reason("edits files with no nearby tests and no verification suite")
		}
	}
	if s.HistoryRuns >= 3 && s.HistoryFailRate > 0.5 {
		rk++
		reason("%.0f%% of the last %d %s runs did not end done", 100*s.HistoryFailRate, s.HistoryRuns, in.Kind)
	}

	r.Complexity = level(cx, 1, 3)
	r.Risk = level(rk, 1, 3)
	r.Tier = tierFor(r.Complexity, r.Risk)

	// Confidence drops for each sign that the evidence is thin or borderline.
	conf := 0.9
	ambiguous := len(s.ReferencedFiles) == 0 && s.BriefBytes < 400
	if ambiguous {
		conf -= 0.2
		reason("the brief names no existing files and is short, so the size is a guess")
	}
	if len(s.MissingFiles) > 0 {
		conf -= 0.05
	}
	if cx == 2 || cx == 4 || rk == 2 || rk == 4 { // one point from the next level
		conf -= 0.1
	}
	if in.Root != "" && !s.GitOK {
		conf -= 0.05
	}
	if s.HistoryRuns < 3 {
		conf -= 0.05
	}
	r.Confidence = math.Round(100*math.Max(0.3, math.Min(0.95, conf))) / 100

	p := in.Cfg.Obj("routing").Obj("preflight")
	limit, hasLimit := ojson.Float(p.Val("max_auto_confidence"))
	uncertain := hasLimit && r.Confidence < limit
	r.Similar = in.Similar
	if r.Similar == nil {
		r.Similar = []semantic.Neighbour{}
	}
	semanticUsed := false
	if uncertain {
		semanticUsed = r.applySemantic(in.Cfg, reason)
	}
	if uncertain && !semanticUsed {
		if amb := p.Str("ambiguous_tier"); amb != "" && tierIndex(amb) > tierIndex(r.Tier) {
			reason("confidence %.2f is below %.2f, so the tier rises to %s", r.Confidence, limit, amb)
			r.Tier = amb
		}
	}

	r.Verification = append(r.Verification, s.VerifySuites...)
	if len(s.SecurityHits) > 0 {
		for _, name := range verify.Suites(in.Cfg) {
			if strings.Contains(name, "security") && !contains(r.Verification, name) {
				r.Verification = append(r.Verification, name)
				reason("adds the %s suite for security-sensitive work", name)
			}
		}
	}
	r.RecommendedBackend, r.RecommendedModel = Recommend(in.Cfg, in.Kind, r.Tier)
	r.EstimatedTokens = estimateTokens(s, r.Complexity)
	return r
}

// applySemantic moves the tier toward the one similar labelled briefs agree
// on, by at most one step, and never below the deterministic tier when the
// risk is high. It needs routing.semantic.min_neighbours neighbours whose
// weighted vote reaches min_agreement. It reports whether it decided the tier.
func (r *Result) applySemantic(cfg *ojson.Object, reason func(string, ...any)) bool {
	sc := cfg.Obj("routing").Obj("semantic")
	minN := 2
	if n, ok := ojson.Float(sc.Val("min_neighbours")); ok {
		minN = int(n)
	}
	agree := 0.6
	if f, ok := ojson.Float(sc.Val("min_agreement")); ok {
		agree = f
	}
	if len(r.Similar) < minN {
		return false
	}
	tier, share := semantic.Vote(r.Similar)
	if tier == "" || share < agree {
		return false
	}
	from, to := tierIndex(r.Tier), tierIndex(tier)
	switch {
	case to > from+1:
		to = from + 1
	case to < from-1:
		to = from - 1
	}
	if r.Risk == "high" && to < from {
		to = from
	}
	next := Tiers[to]
	reason("%d similar labelled briefs (best %.2f, %s) point to %s, so the tier is %s",
		len(r.Similar), r.Similar[0].Similarity, r.Similar[0].ID, tier, next)
	r.Tier = next
	return true
}

func level(score, mediumAt, highAt int) string {
	switch {
	case score > highAt:
		return "high"
	case score > mediumAt:
		return "medium"
	}
	return "low"
}

func tierFor(complexity, risk string) string {
	switch {
	case complexity == "high" && risk == "high":
		return "strongest"
	case complexity == "high" || risk == "high":
		return "strong"
	case complexity == "medium" || risk == "medium":
		return "medium"
	}
	return "cheap"
}

func tierIndex(t string) int {
	for i, x := range Tiers {
		if x == t {
			return i
		}
	}
	return -1
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// estimateTokens is a rough budget: prompt overhead, the named files, and a
// base for the work itself.
func estimateTokens(s Signals, complexity string) int {
	base := map[string]int{"low": 8000, "medium": 25000, "high": 60000}[complexity]
	files := s.ReferencedBytes
	if files > 400_000 {
		files = 400_000
	}
	return base + (s.BriefBytes+5000)/4 + int(files/4)
}

// CLIOf is the CLI a backend runs (its command's first word, without a path or .exe).
func CLIOf(cfg *ojson.Object, backend string) string {
	b := cfg.Obj("backends").Obj(backend)
	if b == nil || len(b.List("command")) == 0 {
		return ""
	}
	exe := filepath.Base(ojson.Str(b.List("command")[0]))
	return strings.TrimSuffix(strings.ToLower(exe), ".exe")
}

// ModelFor is the model routing.models gives a backend's CLI for a tier, or "".
func ModelFor(cfg *ojson.Object, backend, tier string) string {
	models := cfg.Obj("routing").Obj("models")
	if m := models.Obj(backend); m != nil {
		return m.Str(tier)
	}
	return models.Obj(CLIOf(cfg, backend)).Str(tier)
}

// Recommend is the kind's first route step that has a model for the tier,
// with that model; or the first step with its own model.
func Recommend(cfg *ojson.Object, kind, tier string) (string, string) {
	steps := cfg.Obj("kinds").Obj(kind).List("route")
	for _, s := range steps {
		step, _ := s.(*ojson.Object)
		backend := step.Str("backend")
		if m := ModelFor(cfg, backend, tier); m != "" {
			return backend, m
		}
	}
	if len(steps) > 0 {
		step, _ := steps[0].(*ojson.Object)
		model := ""
		if ojson.Truthy(step.Val("model")) {
			model = step.Str("model")
		}
		return step.Str("backend"), model
	}
	return "", ""
}
