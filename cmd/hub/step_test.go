package main

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	restate "github.com/restatedev/sdk-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

// fakeRun is the context Restate gives a step.
type fakeRun struct{ context.Context }

func (fakeRun) Log() *slog.Logger         { return slog.Default() }
func (fakeRun) Request() *restate.Request { return &restate.Request{ID: "inv_1"} }

func TestStepSpan(t *testing.T) {
	spans := tracetest.NewSpanRecorder()
	before := otel.GetTracerProvider()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans)))
	t.Cleanup(func() { otel.SetTracerProvider(before) })

	// The attempt, as Restate passes it on.
	attempt := trace.NewSpanContext(trace.SpanContextConfig{
		TraceID: trace.TraceID{1}, SpanID: trace.SpanID{2}, TraceFlags: trace.FlagsSampled, Remote: true,
	})
	rc := fakeRun{trace.ContextWithRemoteSpanContext(context.Background(), attempt)}

	down := errors.New("graph down")
	var inside trace.SpanContext
	out, err := traced(rc, "read", func(rc restate.RunContext) (int, error) {
		inside = trace.SpanContextFromContext(rc)
		return 7, down
	})
	if out != 7 || err != down {
		t.Errorf("got %d, %v: the step's own result must come back unchanged", out, err)
	}

	ended := spans.Ended()
	if len(ended) != 1 {
		t.Fatalf("%d spans, want 1", len(ended))
	}
	s := ended[0]
	if s.Name() != "read" || s.Parent().SpanID() != attempt.SpanID() || s.SpanContext().TraceID() != attempt.TraceID() {
		t.Errorf("span %q has parent %v", s.Name(), s.Parent())
	}
	if s.Status().Code != codes.Error || s.Status().Description != "graph down" {
		t.Errorf("status = %+v", s.Status())
	}
	if inside.SpanID() != s.SpanContext().SpanID() {
		t.Error("the step doesn't run inside its span")
	}
}
