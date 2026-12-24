// Package verify runs a project's configured checks (tests, linters, type
// checkers, security scanners) and reports machine-checked evidence: each
// check's result and the files changed in the working tree. The model
// proposes; these deterministic checks decide whether it may claim success.
//
// Checks come from the "verification" config block:
//
//	"verification": {
//	  "ttl_seconds": 600,
//	  "output_bytes": 4000,
//	  "suites": {
//	    "code": ["go test ./...", "go vet ./..."],
//	    "security": [["semgrep", "scan", "--config", "auto", "--error"]]
//	  }
//	}
//
// A string check runs through the shell (/bin/sh -c, or cmd /c on Windows); a
// list runs as is, without a shell. Checks run in the project's root folder.
package verify

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"openrouting/internal/ojson"
	"openrouting/internal/py"
	"openrouting/internal/runner"
	"openrouting/internal/sh"
)

// Defaults for the verification block's limits.
const (
	DefaultTTL         = 600
	DefaultOutputBytes = 4000
)

// Check is one command of a suite.
type Check struct {
	Suite   string
	Command string   // as written in the config, for display
	Argv    []string // what runs; nil for a shell command line
}

// Shell reports whether the check is a command line for the shell.
func (c Check) Shell() bool { return c.Argv == nil }

// Result is one finished check.
type Result struct {
	Suite    string    `json:"suite"`
	Command  string    `json:"command"`
	Passed   bool      `json:"passed"`
	Exit     *int      `json:"exit"`
	Seconds  float64   `json:"seconds"`
	TimedOut bool      `json:"timed_out,omitempty"`
	Error    string    `json:"error,omitempty"`  // the check could not start
	Output   string    `json:"output,omitempty"` // the end of stdout and stderr
	Start    time.Time `json:"-"`
}

// Change is one changed path in the working tree (git status --porcelain).
type Change struct {
	Status string `json:"status"` // the two porcelain status letters, e.g. " M", "??", "A "
	Path   string `json:"path"`
}

// Report is the outcome of a verification.
type Report struct {
	Passed  bool     `json:"passed"`
	Suites  []string `json:"suites"`
	Checks  []Result `json:"checks"`
	Changed []Change `json:"changed"`
	// GitOK is false when the changed files could not be read (not a git repo, git missing).
	GitOK   bool    `json:"git_ok"`
	Seconds float64 `json:"seconds"`
}

// Failed is the checks that did not pass.
func (r *Report) Failed() []Result {
	var out []Result
	for _, c := range r.Checks {
		if !c.Passed {
			out = append(out, c)
		}
	}
	return out
}

// Config is the verification block's limits.
type Config struct {
	TTL         int
	OutputBytes int
}

// Settings reads the limits from cfg's verification block, with defaults.
func Settings(cfg *ojson.Object) Config {
	v := cfg.Obj("verification")
	c := Config{TTL: DefaultTTL, OutputBytes: DefaultOutputBytes}
	if n, ok := ojson.Int(v.Val("ttl_seconds")); ok && n > 0 {
		c.TTL = int(n)
	}
	if n, ok := ojson.Int(v.Val("output_bytes")); ok && n >= 0 {
		c.OutputBytes = int(n)
	}
	return c
}

// Suites is the configured suite names, sorted.
func Suites(cfg *ojson.Object) []string {
	names := append([]string(nil), cfg.Obj("verification").Obj("suites").Keys()...)
	sort.Strings(names)
	return names
}

// KindSuites is the suites a kind's "verify" names: every suite for true,
// the listed ones for a list, none when it is missing or false.
func KindSuites(cfg, kind *ojson.Object) []string {
	switch v := kind.Val("verify").(type) {
	case bool:
		if v {
			return Suites(cfg)
		}
	case []any:
		var names []string
		for _, s := range v {
			if name, ok := s.(string); ok {
				names = append(names, name)
			}
		}
		return names
	}
	return nil
}

// LedgerOutputBytes caps the output a failed check keeps in the run ledger.
const LedgerOutputBytes = 1000

// LedgerJSON is the report for a runs.jsonl line: like JSON, but only failed
// checks keep their output, cut to LedgerOutputBytes.
func (r *Report) LedgerJSON() *ojson.Object {
	o := r.JSON()
	for i, c := range o.List("checks") {
		co := c.(*ojson.Object)
		if r.Checks[i].Passed {
			co.Delete("output")
		} else {
			co.Set("output", Tail(r.Checks[i].Output, LedgerOutputBytes))
		}
	}
	return o
}

// Plan turns suite names into checks, in the given order; no names means every suite.
func Plan(cfg *ojson.Object, names []string) ([]Check, error) {
	suites := cfg.Obj("verification").Obj("suites")
	if len(names) == 0 {
		names = Suites(cfg)
	}
	var checks []Check
	for _, name := range names {
		if !suites.Has(name) {
			known := strings.Join(Suites(cfg), ", ")
			if known == "" {
				known = "none configured"
			}
			return nil, fmt.Errorf("unknown verification suite '%s' (known: %s)", name, known)
		}
		list, _ := suites.Val(name).([]any)
		for _, item := range list {
			c, err := checkOf(name, item)
			if err != nil {
				return nil, err
			}
			checks = append(checks, c)
		}
	}
	return checks, nil
}

func checkOf(suite string, item any) (Check, error) {
	switch v := item.(type) {
	case string:
		return Check{Suite: suite, Command: v}, nil
	case []any:
		argv := make([]string, 0, len(v))
		for _, a := range v {
			s, ok := a.(string)
			if !ok {
				return Check{}, fmt.Errorf("verification suite '%s': a check's arguments must be strings", suite)
			}
			argv = append(argv, s)
		}
		if len(argv) == 0 {
			return Check{}, fmt.Errorf("verification suite '%s': a check is an empty list", suite)
		}
		return Check{Suite: suite, Command: strings.Join(argv, " "), Argv: argv}, nil
	}
	return Check{}, fmt.Errorf("verification suite '%s': a check must be a command string or a list of arguments", suite)
}

// Run runs the checks one after another in cwd and reads the changed files.
// Every check runs, even after one fails, so the report is complete. progress,
// when set, is called before each check starts and after it ends.
func Run(checks []Check, cwd string, cfg Config, progress func(c Check, r *Result)) *Report {
	start := time.Now()
	rep := &Report{Passed: true, Checks: []Result{}, Changed: []Change{}, Suites: []string{}}
	seen := map[string]bool{}
	env := os.Environ()
	for _, c := range checks {
		if !seen[c.Suite] {
			seen[c.Suite] = true
			rep.Suites = append(rep.Suites, c.Suite)
		}
		if progress != nil {
			progress(c, nil)
		}
		r := runOne(c, cwd, cfg, env)
		if !r.Passed {
			rep.Passed = false
		}
		rep.Checks = append(rep.Checks, r)
		if progress != nil {
			progress(c, &rep.Checks[len(rep.Checks)-1])
		}
	}
	rep.Changed, rep.GitOK = Changed(cwd)
	rep.Seconds = py.Round(time.Since(start).Seconds(), 1)
	return rep
}

func runOne(c Check, cwd string, cfg Config, env []string) Result {
	start := time.Now()
	r := Result{Suite: c.Suite, Command: c.Command, Start: start}
	var rc int
	var stdout, stderr string
	var timedOut bool
	var err error
	if c.Shell() {
		rc, stdout, stderr, timedOut, err = runner.ExecShell(c.Command, cwd, cfg.TTL, env)
	} else {
		rc, stdout, stderr, timedOut, err = runner.Exec(c.Argv, cwd, cfg.TTL, env)
	}
	r.Seconds = py.Round(time.Since(start).Seconds(), 1)
	if err != nil {
		r.Error = fmt.Sprintf("could not start: %v", err)
		return r
	}
	r.Exit = &rc
	r.TimedOut = timedOut
	r.Passed = rc == 0 && !timedOut
	r.Output = Tail(joinOutput(stdout, stderr), cfg.OutputBytes)
	return r
}

func joinOutput(stdout, stderr string) string {
	stdout = strings.TrimRight(runner.StripANSI(stdout), "\r\n\t ")
	stderr = strings.TrimRight(runner.StripANSI(stderr), "\r\n\t ")
	switch {
	case stdout == "":
		return stderr
	case stderr == "":
		return stdout
	}
	return stdout + "\n" + stderr
}

// Tail keeps about the last n bytes of s, cut at a line start when it can.
func Tail(s string, n int) string {
	if n <= 0 || len(s) <= n {
		return s
	}
	cut := len(s) - n
	for cut < len(s) && !utf8.RuneStart(s[cut]) {
		cut++
	}
	if i := strings.IndexByte(s[cut:], '\n'); i >= 0 && i < len(s)-cut-1 {
		cut += i + 1
	}
	return "...\n" + s[cut:]
}

// Changed lists the working tree's changed and untracked files, as git status
// sees them; ok is false when git fails (not a repo, git missing).
func Changed(cwd string) ([]Change, bool) {
	res, err := sh.Run([]string{"git", "status", "--porcelain", "-z", "--untracked-files=all"}, cwd, nil, 30*time.Second)
	if err != nil || res.RC != 0 {
		return []Change{}, false
	}
	return ParsePorcelain(res.Stdout), true
}

// ParsePorcelain reads `git status --porcelain -z` output. A rename or copy
// is reported under its new path.
func ParsePorcelain(out string) []Change {
	changes := []Change{}
	entries := strings.Split(out, "\x00")
	for i := 0; i < len(entries); i++ {
		e := entries[i]
		if len(e) < 4 {
			continue
		}
		st, path := e[:2], e[3:]
		if st[0] == 'R' || st[0] == 'C' {
			i++ // the next entry is the old path
		}
		changes = append(changes, Change{Status: st, Path: path})
	}
	return changes
}

// JSON is the report as an ordered JSON object, for the ledger and --json.
func (r *Report) JSON() *ojson.Object {
	o := ojson.NewObject()
	o.Set("passed", r.Passed)
	suites := []any{}
	for _, s := range r.Suites {
		suites = append(suites, s)
	}
	o.Set("suites", suites)
	checks := []any{}
	for _, c := range r.Checks {
		co := ojson.NewObject()
		co.Set("suite", c.Suite)
		co.Set("command", c.Command)
		co.Set("passed", c.Passed)
		if c.Exit != nil {
			co.Set("exit", *c.Exit)
		} else {
			co.Set("exit", nil)
		}
		co.Set("seconds", c.Seconds)
		if c.TimedOut {
			co.Set("timed_out", true)
		}
		if c.Error != "" {
			co.Set("error", c.Error)
		}
		co.Set("output", c.Output)
		checks = append(checks, co)
	}
	o.Set("checks", checks)
	changed := []any{}
	for _, c := range r.Changed {
		co := ojson.NewObject()
		co.Set("status", c.Status)
		co.Set("path", c.Path)
		changed = append(changed, co)
	}
	o.Set("changed", changed)
	o.Set("git_ok", r.GitOK)
	o.Set("seconds", r.Seconds)
	return o
}

// Describe is a one-line summary of a result, e.g. "FAIL  go test ./... (exit 1, 3.2s)".
func Describe(r Result) string {
	word := "PASS"
	if !r.Passed {
		word = "FAIL"
	}
	var detail string
	switch {
	case r.Error != "":
		detail = r.Error
	case r.TimedOut:
		detail = fmt.Sprintf("time limit reached after %ss", py.FloatRepr(r.Seconds))
	case r.Exit != nil:
		detail = fmt.Sprintf("exit %d, %ss", *r.Exit, py.FloatRepr(r.Seconds))
	}
	return fmt.Sprintf("%s  [%s] %s (%s)", word, r.Suite, r.Command, detail)
}
