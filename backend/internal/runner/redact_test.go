package runner

import (
	"context"
	"errors"
	"strings"
	"testing"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

// A runner span goes to a trace collector, so neither its error nor a plugin's
// attributes may carry a secret of the run.
func TestARunnerSpanHidesTheRunsSecrets(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	previous := runnerMetrics.tracer
	runnerMetrics.tracer = sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder)).Tracer("test")
	defer func() { runnerMetrics.tracer = previous }()

	step := StepSpec{ExecutionID: "run-1", Redact: func(text string) string {
		return strings.ReplaceAll(text, "hunter2-token", "********")
	}}
	step.Node.ID = "tests"

	ctx, span := startStepSpan(context.Background(), step, "local")
	recordPluginSpanAttributes(ctx, map[string]string{"tool.argument": "token=hunter2-token"}, step.Redact)
	finishStepSpan(ctx, span, step, errors.New("server refused hunter2-token"))

	ended := recorder.Ended()
	if len(ended) != 1 {
		t.Fatalf("spans = %d", len(ended))
	}
	if got := ended[0].Status().Description; got != "server refused ********" {
		t.Errorf("status = %q", got)
	}
	if got, _ := attrValue(ended[0].Attributes(), pluginSpanAttributePrefix+"tool.argument"); got != "token=********" {
		t.Errorf("attribute = %q", got)
	}
}
