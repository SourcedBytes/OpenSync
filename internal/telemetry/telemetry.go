// Package telemetry exports OpenTelemetry traces of routed runs and
// verifications, following the GenAI semantic conventions where they apply
// (gen_ai.operation.name, gen_ai.agent.name, gen_ai.request.model,
// gen_ai.usage.*). It is off unless an OTLP endpoint is configured with the
// standard environment variables (OTEL_EXPORTER_OTLP_ENDPOINT or
// OTEL_EXPORTER_OTLP_TRACES_ENDPOINT), and OTEL_SDK_DISABLED=true turns it off.
//
// Spans carry sizes, models, tokens, outcomes and check results, never the
// brief, prompt or reply text.
package telemetry

import (
	"context"
	"os"
	"strconv"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"

	"openrouting/internal/evidence"
	"openrouting/internal/ojson"
	"openrouting/internal/runner"
	"openrouting/internal/verify"
)

// Name is the instrumentation scope and service name.
const Name = "openroute"

// Enabled reports whether the environment asks for traces.
func Enabled() bool {
	if strings.EqualFold(strings.TrimSpace(os.Getenv("OTEL_SDK_DISABLED")), "true") {
		return false
	}
	return os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT") != "" || os.Getenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT") != ""
}

// Tracer is a started trace exporter; the zero-cost no-op one when disabled.
type Tracer struct {
	trace.Tracer
	provider *sdktrace.TracerProvider
}

// Start returns a Tracer: an OTLP/HTTP exporter when Enabled, otherwise a no-op.
// The exporter reads its endpoint, headers and protocol options from the
// standard OTEL_* variables. A setup error yields a no-op tracer and the error.
func Start(version string) (*Tracer, error) {
	if !Enabled() {
		return noopTracer(), nil
	}
	return StartWith(version, nil)
}

// StartWith starts a tracer with the given exporter (nil: OTLP/HTTP from the environment).
func StartWith(version string, exp sdktrace.SpanExporter) (*Tracer, error) {
	if exp == nil {
		var err error
		exp, err = otlptracehttp.New(context.Background())
		if err != nil {
			return noopTracer(), err
		}
	}
	res, err := resource.Merge(resource.Default(), resource.NewSchemaless(
		attribute.String("service.name", Name),
		attribute.String("service.version", version),
	))
	if err != nil {
		res = resource.Default()
	}
	tp := sdktrace.NewTracerProvider(sdktrace.WithBatcher(exp), sdktrace.WithResource(res))
	return &Tracer{Tracer: tp.Tracer(Name, trace.WithInstrumentationVersion(version)), provider: tp}, nil
}

func noopTracer() *Tracer {
	return &Tracer{Tracer: noop.NewTracerProvider().Tracer(Name)}
}

// Shutdown flushes pending spans, waiting at most five seconds.
func (t *Tracer) Shutdown() error {
	if t == nil || t.provider == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return t.provider.Shutdown(ctx)
}

// Run describes one finished `openroute run`, for RecordRun.
type Run struct {
	Project     string
	Kind, Mode  string
	BriefBytes  int
	PromptBytes int
	Start       time.Time
	Exit        int
	Attempts    []runner.Attempt
	Evidence    *evidence.Report
	Report      *verify.Report
}

// providerOf guesses gen_ai.provider.name from a backend's CLI.
func providerOf(command string) string {
	switch {
	case strings.Contains(command, "claude"):
		return "anthropic"
	case strings.Contains(command, "codex"):
		return "openai"
	}
	return ""
}

// RecordRun writes a finished run as a trace: an "openroute run KIND" span
// with one "invoke_agent BACKEND" span per attempt and one span per
// verification check, timed as they happened.
func (t *Tracer) RecordRun(r Run, commandOf func(backend string) string) {
	end := time.Now()
	ctx, root := t.Tracer.Start(context.Background(), "openroute run "+r.Kind,
		trace.WithTimestamp(r.Start), trace.WithSpanKind(trace.SpanKindInternal))
	root.SetAttributes(
		attribute.String("openroute.project", r.Project),
		attribute.String("openroute.kind", r.Kind),
		attribute.String("openroute.mode", r.Mode),
		attribute.Int("openroute.brief_bytes", r.BriefBytes),
		attribute.Int("openroute.prompt_bytes", r.PromptBytes),
		attribute.Int("openroute.exit_code", r.Exit),
		attribute.Int("openroute.attempts", len(r.Attempts)),
	)
	if n := len(r.Attempts); n > 0 {
		last := r.Attempts[n-1]
		root.SetAttributes(attribute.String("openroute.backend", last.Backend),
			attribute.String("openroute.outcome", last.Outcome))
		if f := runner.Classify(last); f != "" {
			root.SetAttributes(attribute.String("openroute.failure", f), attribute.String("error.type", f))
		}
		if last.Status != "" {
			root.SetAttributes(attribute.String("openroute.status", last.Status))
		}
	}
	for _, a := range r.Attempts {
		recordAttempt(ctx, t.Tracer, a, commandOf)
	}
	if ev := r.Evidence; ev != nil {
		root.SetAttributes(
			attribute.Int("openroute.evidence.citations", len(ev.Citations)),
			attribute.Int("openroute.evidence.bad_citations", len(ev.Bad())),
		)
		if ev.GitOK {
			files, added, removed := 0, 0, 0
			for _, c := range ev.Changes {
				if c.Preexisting {
					continue
				}
				files++
				if c.Added != nil {
					added += *c.Added
				}
				if c.Removed != nil {
					removed += *c.Removed
				}
			}
			root.SetAttributes(attribute.Int("openroute.changes.files", files),
				attribute.Int("openroute.changes.lines_added", added),
				attribute.Int("openroute.changes.lines_removed", removed))
		}
	}
	if r.Report != nil {
		root.SetAttributes(attribute.Bool("openroute.verified", r.Report.Passed))
		recordChecks(ctx, t.Tracer, r.Report)
	}
	if r.Exit != 0 {
		root.SetStatus(codes.Error, "exit code "+strconv.Itoa(r.Exit))
	}
	root.End(trace.WithTimestamp(end))
}

func recordAttempt(ctx context.Context, tr trace.Tracer, a runner.Attempt, commandOf func(string) string) {
	start := a.Start
	if start.IsZero() {
		start = time.Now()
	}
	_, span := tr.Start(ctx, "invoke_agent "+a.Backend, trace.WithTimestamp(start), trace.WithSpanKind(trace.SpanKindClient))
	span.SetAttributes(
		attribute.String("gen_ai.operation.name", "invoke_agent"),
		attribute.String("gen_ai.agent.name", a.Backend),
		attribute.String("openroute.outcome", a.Outcome),
	)
	if commandOf != nil {
		if p := providerOf(commandOf(a.Backend)); p != "" {
			span.SetAttributes(attribute.String("gen_ai.provider.name", p))
		}
	}
	if a.Model != nil && *a.Model != "" {
		span.SetAttributes(attribute.String("gen_ai.request.model", *a.Model))
	}
	if a.Status != "" {
		span.SetAttributes(attribute.String("openroute.status", a.Status))
	}
	if a.RC != nil {
		span.SetAttributes(attribute.Int("process.exit.code", *a.RC))
	}
	span.SetAttributes(tokenAttrs(a.Tokens)...)
	if f := runner.Classify(a); f != "" {
		span.SetAttributes(attribute.String("openroute.failure", f), attribute.String("error.type", f))
		if f != runner.FailBlocked && f != runner.FailBudget {
			span.SetStatus(codes.Error, a.Reason)
		}
	}
	span.End(trace.WithTimestamp(start.Add(time.Duration(a.Seconds * float64(time.Second)))))
}

// tokenAttrs maps the ledger's token counts to gen_ai.usage.* attributes.
func tokenAttrs(tokens *ojson.Object) []attribute.KeyValue {
	if tokens == nil {
		return nil
	}
	names := map[string]string{
		"input":       "gen_ai.usage.input_tokens",
		"output":      "gen_ai.usage.output_tokens",
		"cache_read":  "gen_ai.usage.cache_read.input_tokens",
		"cache_write": "gen_ai.usage.cache_creation.input_tokens",
		"total":       "openroute.usage.total_tokens",
	}
	var out []attribute.KeyValue
	for _, k := range tokens.Keys() {
		if k == "cost_usd" {
			if f, ok := ojson.Float(tokens.Val(k)); ok {
				out = append(out, attribute.Float64("openroute.usage.cost_usd", f))
			}
			continue
		}
		if key, ok := names[k]; ok {
			if n, ok := ojson.Int(tokens.Val(k)); ok {
				out = append(out, attribute.Int64(key, n))
			}
		}
	}
	return out
}

func recordChecks(ctx context.Context, tr trace.Tracer, rep *verify.Report) {
	for _, c := range rep.Checks {
		start := c.Start
		if start.IsZero() {
			start = time.Now()
		}
		_, span := tr.Start(ctx, "verify "+c.Suite, trace.WithTimestamp(start))
		span.SetAttributes(
			attribute.String("openroute.check.suite", c.Suite),
			attribute.String("openroute.check.command", c.Command),
			attribute.Bool("openroute.check.passed", c.Passed),
		)
		if c.Exit != nil {
			span.SetAttributes(attribute.Int("process.exit.code", *c.Exit))
		}
		if c.TimedOut {
			span.SetAttributes(attribute.Bool("openroute.check.timed_out", true))
		}
		if !c.Passed {
			msg := c.Error
			if msg == "" {
				msg = "check failed"
			}
			span.SetStatus(codes.Error, msg)
		}
		span.End(trace.WithTimestamp(start.Add(time.Duration(c.Seconds * float64(time.Second)))))
	}
}

// RecordVerify writes a standalone `openroute verify` as an "openroute verify"
// span with one span per check.
func (t *Tracer) RecordVerify(project string, start time.Time, rep *verify.Report) {
	ctx, root := t.Tracer.Start(context.Background(), "openroute verify", trace.WithTimestamp(start))
	root.SetAttributes(
		attribute.String("openroute.project", project),
		attribute.Bool("openroute.verified", rep.Passed),
		attribute.Int("openroute.checks", len(rep.Checks)),
		attribute.Int("openroute.checks_failed", len(rep.Failed())),
	)
	recordChecks(ctx, t.Tracer, rep)
	if !rep.Passed {
		root.SetStatus(codes.Error, "verification failed")
	}
	root.End()
}
