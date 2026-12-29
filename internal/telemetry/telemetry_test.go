package telemetry

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

// logRecorder keeps the log records it's sent.
type logRecorder struct {
	mu      sync.Mutex
	records []sdklog.Record
}

func (l *logRecorder) OnEmit(_ context.Context, r *sdklog.Record) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.records = append(l.records, r.Clone())
	return nil
}
func (*logRecorder) Enabled(context.Context, sdklog.EnabledParameters) bool { return true }
func (*logRecorder) Shutdown(context.Context) error                         { return nil }
func (*logRecorder) ForceFlush(context.Context) error                       { return nil }

// record sends telemetry to memory for one test.
func record(t *testing.T) (*tracetest.SpanRecorder, *logRecorder) {
	t.Helper()
	logger, tracers, out, flags := slog.Default(), otel.GetTracerProvider(), log.Writer(), log.Flags()
	meters := otel.GetMeterProvider()
	t.Cleanup(func() {
		slog.SetDefault(logger)
		otel.SetTracerProvider(tracers)
		otel.SetMeterProvider(meters)
		log.SetOutput(out)
		log.SetFlags(flags)
	})
	spans, logs := tracetest.NewSpanRecorder(), &logRecorder{}
	start("test", spans, logs, sdkmetric.NewManualReader())
	return spans, logs
}

func attrs(s sdktrace.ReadOnlySpan) map[string]string {
	m := map[string]string{}
	for _, a := range s.Attributes() {
		m[string(a.Key)] = a.Value.Emit()
	}
	return m
}

func TestNothingSentWithoutAddress(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	before := slog.Default()
	stop, err := Setup(context.Background(), "test")
	if err != nil {
		t.Fatal(err)
	}
	if slog.Default() != before {
		t.Error("the logger changed")
	}
	if _, span := otel.Tracer(scope).Start(context.Background(), "x"); span.IsRecording() {
		t.Error("spans are being recorded")
	}
	if err := stop(context.Background()); err != nil {
		t.Error(err)
	}
}

func TestSpansOnlyInsideATrace(t *testing.T) {
	spans, _ := record(t)
	_, end := Start(context.Background(), "refresh")
	end(errors.New("ignored"))
	if n := len(spans.Ended()); n != 0 {
		t.Fatalf("%d spans outside a trace", n)
	}

	ctx, root := otel.Tracer(scope).Start(context.Background(), "root")
	ctx = WithJob(ctx, "order-1-batch-02-mix")
	_, end = Start(ctx, "step", attribute.String("a", "b"))
	end(errors.New("graph down"))
	root.End()

	got := spans.Ended()
	if len(got) != 2 {
		t.Fatalf("%d spans, want 2", len(got))
	}
	if s := got[0].Status(); s.Code != codes.Error || s.Description != "graph down" {
		t.Errorf("status = %+v", s)
	}
	for _, s := range got { // the root was labelled after it started
		if a := attrs(s); a["factory.order"] != "order-1" || a["factory.job"] != "order-1-batch-02-mix" {
			t.Errorf("%s: attributes = %v", s.Name(), a)
		}
	}
}

func TestJobWithoutAnOrder(t *testing.T) {
	if got := jobLabels("test-job-1"); len(got) != 1 || got[0].Key != jobKey {
		t.Errorf("labels = %v", got)
	}
	if got := jobLabels(""); got != nil {
		t.Errorf("labels = %v", got)
	}
}

func TestLogs(t *testing.T) {
	_, logs := record(t)
	var pod bytes.Buffer
	log.SetOutput(&pod)

	ctx, span := otel.Tracer(scope).Start(WithOrder(context.Background(), "order-1"), "root")
	slog.InfoContext(ctx, "order split", "quantity", 1000)
	slog.InfoContext(PodOnly(ctx), "chat question", "question", "private")

	if s := pod.String(); !strings.Contains(s, "INFO order split quantity=1000") || !strings.Contains(s, "private") {
		t.Errorf("pod's log = %q", s)
	}
	if len(logs.records) != 1 {
		t.Fatalf("%d logs sent, want 1", len(logs.records))
	}
	r := logs.records[0]
	if r.Body().AsString() != "order split" || r.TraceID() != span.SpanContext().TraceID() {
		t.Errorf("sent %q in trace %s", r.Body().AsString(), r.TraceID())
	}
	found := false
	r.WalkAttributes(func(a attribute.KeyValue) bool {
		found = found || (string(a.Key) == "factory.order" && a.Value.AsString() == "order-1")
		return true
	})
	if !found {
		t.Error("no order ID on the log line")
	}
}

func TestHandle(t *testing.T) {
	spans, _ := record(t)
	srv := httptest.NewServer(Handle("POST /x", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Errorf("flush: %v", err)
		}
		if !trace.SpanContextFromContext(r.Context()).IsValid() {
			t.Error("no trace in the request")
		}
	})))
	defer srv.Close()
	req, _ := http.NewRequest(http.MethodPost, srv.URL, nil)
	const theirs = "4bf92f3577b34da6a3ce929d0e0e4736"
	req.Header.Set("traceparent", "00-"+theirs+"-00f067aa0ba902b7-01")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, res.Body)
	res.Body.Close()
	srv.Close() // waits for the handler, so the span has ended

	got := spans.Ended()
	if len(got) != 1 || got[0].Name() != "POST /x" {
		t.Fatalf("spans = %v", got)
	}
	if got[0].SpanContext().TraceID().String() == theirs {
		t.Error("carried on the caller's trace")
	}
}
