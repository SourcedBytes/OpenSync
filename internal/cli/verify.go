package cli

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"openrouting/internal/config"
	"openrouting/internal/evidence"
	"openrouting/internal/ojson"
	"openrouting/internal/projects"
	"openrouting/internal/py"
	"openrouting/internal/runner"
	"openrouting/internal/telemetry"
	"openrouting/internal/verify"
)

// Exit codes of `openroute verify`.
const (
	ExitVerifyFailed = 1
)

type verifyArgs struct {
	suites  []string
	jsonOut bool
	ttl     int
}

func (a *app) verifyCommand() *cobra.Command {
	var va verifyArgs
	cmd := &cobra.Command{
		Use:   "verify [SUITE...]",
		Short: "run the project's verification checks and report the evidence",
		Long: "Run the checks listed under verification.suites in the config, in the project's root\n" +
			"folder, and report each check's result and the files changed in the working tree.\n\n" +
			"With no SUITE, every suite runs. A string check runs through the shell; a list runs as is.\n" +
			"Example config:\n\n" +
			"  \"verification\": {\"suites\": {\"code\": [\"go test ./...\", \"go vet ./...\"]}}\n\n" +
			"Exit codes: 0 every check passed, 1 a check failed, 2 no suites configured or bad config.",
		RunE: func(cmd *cobra.Command, args []string) error {
			va.suites = args
			return a.do(func() (int, error) { return cmdVerify(a.cwd(), va) })
		},
	}
	f := cmd.Flags()
	f.BoolVar(&va.jsonOut, "json", false, "print the report as JSON")
	f.IntVar(&va.ttl, "ttl", 0, "time limit per check in seconds (default: verification.ttl_seconds)")
	return cmd
}

func cmdVerify(cwd string, va verifyArgs) (int, error) {
	if abs, err := filepath.Abs(cwd); err == nil {
		cwd = abs
	}
	project, cfg, err := projectAndConfig(cwd, false)
	if err != nil {
		var ce *config.Error
		if errors.As(err, &ce) {
			errf("%s", ce.Msg)
			return 2, nil
		}
		return 1, err
	}
	if len(verify.Suites(cfg)) == 0 {
		errf("no verification suites configured; add some to the config, e.g.\n" +
			"  \"verification\": {\"suites\": {\"code\": [\"go test ./...\", \"go vet ./...\"]}}\n" +
			"(global: " + config.GlobalPath() + ", this project: " + project.ConfigPath() + ")")
		return 2, nil
	}
	checks, err := verify.Plan(cfg, va.suites)
	if err != nil {
		errf("%s", err)
		return 2, nil
	}
	settings := verify.Settings(cfg)
	if va.ttl > 0 {
		settings.TTL = va.ttl
	}
	root := project.Root
	if root == "" {
		root = cwd
	}
	progress := func(c verify.Check, r *verify.Result) {
		if r == nil {
			errf("verify [%s] %s", c.Suite, c.Command)
		}
	}
	start := time.Now()
	rep := verify.Run(checks, root, settings, progress)
	if telemetry.Enabled() {
		withTracer(func(t *telemetry.Tracer) { t.RecordVerify(project.ID, start, rep) })
	}
	if va.jsonOut {
		out("%s", ojson.MarshalIndent(rep.JSON()))
	} else {
		printReport(rep)
	}
	if rep.Passed {
		return 0, nil
	}
	return ExitVerifyFailed, nil
}

func printReport(rep *verify.Report) {
	for _, c := range rep.Checks {
		out("%s", verify.Describe(c))
		if !c.Passed && c.Output != "" {
			for _, line := range strings.Split(c.Output, "\n") {
				out("      %s", strings.TrimRight(line, "\r"))
			}
		}
	}
	switch {
	case !rep.GitOK:
		out("changed files: unknown (git status failed)")
	case len(rep.Changed) == 0:
		out("changed files: none")
	default:
		out("changed files (%d):", len(rep.Changed))
		for _, c := range rep.Changed {
			out("  %s %s", c.Status, c.Path)
		}
	}
	failed := len(rep.Failed())
	verdict := "PASSED"
	if failed > 0 {
		verdict = "FAILED"
	}
	out("verification %s: %d of %d checks passed in %ss", verdict, len(rep.Checks)-failed, len(rep.Checks),
		py.FloatRepr(rep.Seconds))
}

// verifyDoctorLine is the doctor's line about verification.
func verifyDoctorLine(cfg *ojson.Object) string {
	suites := verify.Suites(cfg)
	if len(suites) == 0 {
		return "[skip] verification: no suites configured (see `openroute verify --help`)"
	}
	return fmt.Sprintf("[ ok ] verification suites: %s", strings.Join(suites, ", "))
}

// gate runs the kind's checks after a backend reported DONE. When one fails,
// the attempt becomes "unverified" and the run exits ExitUnverified, so the
// agent's DONE does not stand on its own word.
func gate(checks []verify.Check, project *projects.Project, cwd string, cfg *ojson.Object,
	last *runner.Attempt, code int) (*verify.Report, int) {
	root := project.Root
	if root == "" {
		root = cwd
	}
	errf("verifying DONE with %d checks", len(checks))
	rep := verify.Run(checks, root, verify.Settings(cfg), func(c verify.Check, r *verify.Result) {
		if r != nil {
			errf("%s", verify.Describe(*r))
		}
	})
	if rep.Passed {
		errf("verification passed: %d of %d checks in %ss", len(rep.Checks), len(rep.Checks), py.FloatRepr(rep.Seconds))
		return rep, code
	}
	failed := rep.Failed()
	for _, f := range failed {
		if f.Output != "" {
			errf("output of %s:\n%s", f.Command, verify.Tail(f.Output, verify.LedgerOutputBytes))
		}
	}
	reason := fmt.Sprintf("%d of %d verification checks failed", len(failed), len(rep.Checks))
	if last.Outcome == "unverified" && last.Reason != "" {
		last.Reason += "; " + reason
	} else {
		last.Reason = "reported DONE, but " + reason
	}
	last.Outcome = "unverified"
	errf("%s; the run is not done (exit %d)", last.Reason, runner.ExitUnverified)
	return rep, runner.ExitUnverified
}

// checkEvidence checks the citations under EVIDENCE: in a finished attempt's
// reply and, for write kinds, records what the run changed. With
// evidence.strict, a DONE whose citations do not all hold is "unverified".
func checkEvidence(last *runner.Attempt, root string, before map[string]bool, write bool,
	cfg *ojson.Object, code int) (*evidence.Report, int) {
	ev := evidence.Gather(last.Text, root, before, write)
	errf("%s", ev.Summary())
	bad := ev.Bad()
	for _, c := range bad {
		errf("  citation %s: %s", c.Text, c.Problem)
	}
	strict := ojson.Truthy(cfg.Obj("evidence").Val("strict"))
	if strict && last.Status == "DONE" && len(bad) > 0 {
		last.Outcome = "unverified"
		last.Reason = fmt.Sprintf("reported DONE, but %d of %d evidence citations do not exist", len(bad), len(ev.Citations))
		errf("%s; the run is not done (exit %d, evidence.strict is on)", last.Reason, runner.ExitUnverified)
		return ev, runner.ExitUnverified
	}
	return ev, code
}

// withTracer starts the OTLP tracer, hands it to f and flushes it. Problems
// are warnings: tracing never changes a run's result.
func withTracer(f func(t *telemetry.Tracer)) {
	t, err := telemetry.Start(Version)
	if err != nil {
		errf("warning: tracing is off: %v", err)
		return
	}
	f(t)
	if err := t.Shutdown(); err != nil {
		errf("warning: could not send the trace: %v", err)
	}
}

// traceRun sends a finished run's trace when tracing is configured.
func traceRun(r telemetry.Run, backends *ojson.Object) {
	if !telemetry.Enabled() {
		return
	}
	commandOf := func(name string) string {
		if b := backends.Obj(name); b != nil && len(b.List("command")) > 0 {
			return ojson.Str(b.List("command")[0])
		}
		return ""
	}
	withTracer(func(t *telemetry.Tracer) { t.RecordRun(r, commandOf) })
}
