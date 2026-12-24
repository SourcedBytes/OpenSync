package telemetry

import (
	"context"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"openrouting/internal/evidence"
	"openrouting/internal/ojson"
	"openrouting/internal/runner"
	"openrouting/internal/verify"
)

func attrs(kvs []attribute.KeyValue) map[string]attribute.Value {
	m := map[string]attribute.Value{}
	for _, kv := range kvs {
		m[string(kv.Key)] = kv.Value
	}
	return m
}

func TestEnabled(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", "")
	t.Setenv("OTEL_SDK_DISABLED", "")
	if Enabled() {
		t.Fatal("no endpoint: off")
	}
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://localhost:4318")
	if !Enabled() {
		t.Fatal("endpoint set: on")
	}
	t.Setenv("OTEL_SDK_DISABLED", "TRUE")
	if Enabled() {
		t.Fatal("OTEL_SDK_DISABLED wins")
	}
	tr, err := Start("test")
	if err != nil || tr.provider != nil {
		t.Fatal("disabled Start gives a no-op tracer")
	}
	if err := tr.Shutdown(); err != nil {
		t.Fatal(err)
	}
}

func TestRecordRun(t *testing.T) {
	exp := tracetest.NewInMemoryExporter()
	tr, err := StartWith("9.9.9", exp)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now().Add(-10 * time.Second)
	model := "sonnet"
	rc0 := 0
	tokens := ojson.NewObject()
	tokens.Set("input", 120)
	tokens.Set("output", 30)
	tokens.Set("cost_usd", 0.05)
	exit1 := 1
	two := 2
	run := Run{
		Project: "github-com-me-app", Kind: "code", Mode: "write", BriefBytes: 100, PromptBytes: 900,
		Start: start, Exit: runner.ExitUnverified,
		Attempts: []runner.Attempt{
			{Backend: "codex", Outcome: "unavailable", Hit: "usage limit", Start: start, Seconds: 1, Tokens: ojson.NewObject()},
			{Backend: "claude", Model: &model, Outcome: "unverified", Status: "DONE", RC: &rc0, Start: start.Add(time.Second), Seconds: 5, Tokens: tokens},
		},
		Evidence: &evidence.Report{HasSection: true, GitOK: true,
			Citations: []evidence.Citation{{Text: "a.go:1", OK: true}, {Text: "b.go:9", Problem: "no such file"}},
			Changes:   []evidence.Change{{Path: "a.go", Added: &two, Removed: &two}}},
		Report: &verify.Report{Passed: false, Checks: []verify.Result{
			{Suite: "code", Command: "go test ./...", Exit: &exit1, Seconds: 2, Start: start.Add(6 * time.Second)}}},
	}
	tr.RecordRun(run, func(b string) string { return b })
	if err := tr.provider.ForceFlush(context.Background()); err != nil {
		t.Fatal(err)
	}
	spans := exp.GetSpans()
	defer tr.Shutdown()
	if len(spans) != 4 {
		t.Fatalf("%d spans", len(spans))
	}
	byName := map[string]tracetest.SpanStub{}
	for _, s := range spans {
		byName[s.Name] = s
	}
	root, ok := byName["openroute run code"]
	if !ok || root.Status.Code != codes.Error || !root.StartTime.Equal(start) {
		t.Fatalf("%+v", root)
	}
	ra := attrs(root.Attributes)
	if ra["openroute.failure"].AsString() != "unverified" || ra["openroute.verified"].AsBool() ||
		ra["openroute.evidence.bad_citations"].AsInt64() != 1 || ra["openroute.changes.lines_added"].AsInt64() != 2 {
		t.Fatal(ra)
	}
	claude := byName["invoke_agent claude"]
	ca := attrs(claude.Attributes)
	if ca["gen_ai.operation.name"].AsString() != "invoke_agent" || ca["gen_ai.request.model"].AsString() != "sonnet" ||
		ca["gen_ai.provider.name"].AsString() != "anthropic" || ca["gen_ai.usage.input_tokens"].AsInt64() != 120 ||
		ca["gen_ai.usage.output_tokens"].AsInt64() != 30 || ca["openroute.usage.cost_usd"].AsFloat64() != 0.05 {
		t.Fatal(ca)
	}
	if claude.Parent.SpanID() != root.SpanContext.SpanID() || claude.EndTime.Sub(claude.StartTime) != 5*time.Second {
		t.Fatalf("%+v", claude)
	}
	codex := attrs(byName["invoke_agent codex"].Attributes)
	if codex["openroute.failure"].AsString() != "quota" || codex["gen_ai.provider.name"].AsString() != "openai" {
		t.Fatal(codex)
	}
	check := byName["verify code"]
	if check.Status.Code != codes.Error || attrs(check.Attributes)["process.exit.code"].AsInt64() != 1 {
		t.Fatalf("%+v", check)
	}
	for _, s := range spans {
		for _, kv := range s.Attributes {
			if kv.Key == "openroute.prompt" || kv.Key == "openroute.reply" {
				t.Fatal("spans must not carry text")
			}
		}
	}
}

func TestRecordVerify(t *testing.T) {
	exp := tracetest.NewInMemoryExporter()
	tr, _ := StartWith("1", exp)
	zero := 0
	tr.RecordVerify("p", time.Now(), &verify.Report{Passed: true, Checks: []verify.Result{{Suite: "s", Command: "c", Passed: true, Exit: &zero}}})
	tr.provider.ForceFlush(context.Background())
	spans := exp.GetSpans()
	defer tr.Shutdown()
	if len(spans) != 2 || spans[1].Name != "openroute verify" && spans[0].Name != "openroute verify" {
		t.Fatalf("%+v", spans)
	}
}
