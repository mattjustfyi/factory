// Package telemetry sends the hub's and the web app's traces, logs and metrics to the
// address in OTEL_EXPORTER_OTLP_ENDPOINT, over OpenTelemetry. With no address,
// nothing is sent and the rest of the package does nothing.
//
// Everything is sent in the background, and dropped if nobody is there to take
// it, so the factory never waits for it.
package telemetry

import (
	"context"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"go.opentelemetry.io/contrib/bridges/otelslog"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploghttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

const scope = "github.com/mattjustfyi/factory"

// The order and job a span or log line is about. A trace can't follow a whole
// order, so these are how to find everything about one.
const (
	orderKey = "factory.order"
	jobKey   = "factory.job"
)

// Setup starts sending traces, logs and metrics as service. Call it before anything
// takes a copy of slog's default logger. The func it returns sends what's left.
func Setup(ctx context.Context, service string) (func(context.Context) error, error) {
	if os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT") == "" {
		return func(context.Context) error { return nil }, nil
	}
	// Both read the address themselves.
	spans, err := otlptracehttp.New(ctx)
	if err != nil {
		return nil, fmt.Errorf("telemetry: traces: %w", err)
	}
	logs, err := otlploghttp.New(ctx)
	if err != nil {
		return nil, fmt.Errorf("telemetry: logs: %w", err)
	}
	metrics, err := otlpmetrichttp.New(ctx)
	if err != nil {
		return nil, fmt.Errorf("telemetry: metrics: %w", err)
	}
	return start(service, sdktrace.NewBatchSpanProcessor(spans), sdklog.NewBatchProcessor(logs),
		sdkmetric.NewPeriodicReader(metrics, sdkmetric.WithInterval(metricsEvery))), nil
}

func start(service string, spans sdktrace.SpanProcessor, logs sdklog.Processor, metrics sdkmetric.Reader) func(context.Context) error {
	res := resource.NewSchemaless(attribute.String("service.name", service))
	tracers := sdktrace.NewTracerProvider(sdktrace.WithResource(res),
		sdktrace.WithSpanProcessor(labelSpans{}), sdktrace.WithSpanProcessor(spans))
	otel.SetTracerProvider(tracers)
	loggers := sdklog.NewLoggerProvider(sdklog.WithResource(res), sdklog.WithProcessor(logs))
	meters := sdkmetric.NewMeterProvider(sdkmetric.WithResource(res), sdkmetric.WithReader(metrics))
	otel.SetMeterProvider(meters)
	// Memory is also each service's heartbeat: an alert fires when it stops.
	if err := reportMemory(); err != nil {
		slog.Warn("memory not reported", "err", err)
	}

	// slog's own handler writes through the log package, and SetDefault points
	// the log package back at slog, which would go round for ever. Pointing it
	// at stderr again keeps the pod's log as it was.
	pod := slog.Default().Handler()
	flags := log.Flags()
	slog.SetDefault(slog.New(&handler{pod: pod, sent: otelslog.NewHandler(scope, otelslog.WithLoggerProvider(loggers))}))
	log.SetOutput(os.Stderr)
	log.SetFlags(flags)

	return func(ctx context.Context) error {
		return errors.Join(tracers.Shutdown(ctx), loggers.Shutdown(ctx), meters.Shutdown(ctx))
	}
}

// metricsEvery is how often the metrics are sent.
const metricsEvery = 15 * time.Second

// Meter makes the factory's metrics. Without Setup, or an address, they go
// nowhere.
func Meter() metric.Meter { return otel.Meter(scope) }

// statmFile is Linux's count of this program's memory, in pages.
const statmFile = "/proc/self/statm"

// reportMemory reports the memory this program holds, from Linux's count of
// its pages in use.
func reportMemory() error {
	// Checked first: a callback that fails stops all the metrics being sent,
	// and only Linux has the file.
	if _, err := os.ReadFile(statmFile); err != nil {
		return err
	}
	_, err := Meter().Int64ObservableGauge("factory.memory", metric.WithUnit("By"),
		metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
			statm, err := os.ReadFile(statmFile)
			if err != nil {
				return err
			}
			var size, resident int64
			if _, err := fmt.Sscan(string(statm), &size, &resident); err != nil {
				return err
			}
			o.Observe(resident * int64(os.Getpagesize()))
			return nil
		}))
	return err
}

type labelsKey struct{}

// WithOrder labels every span and log line made with ctx with an order's ID.
func WithOrder(ctx context.Context, order string) context.Context {
	return withLabels(ctx, orderLabels(order))
}

// WithJob labels every span and log line made with ctx with a job's ID, and its
// order's.
func WithJob(ctx context.Context, job string) context.Context {
	return withLabels(ctx, jobLabels(job))
}

func withLabels(ctx context.Context, labels []attribute.KeyValue) context.Context {
	trace.SpanFromContext(ctx).SetAttributes(labels...)
	return context.WithValue(ctx, labelsKey{}, labels)
}

func orderLabels(order string) []attribute.KeyValue {
	if order == "" {
		return nil
	}
	return []attribute.KeyValue{attribute.String(orderKey, order)}
}

// jobLabels finds the order in the job's ID, which is <order>-batch-<n>-<step>.
// A job started by hand can have any ID, and has no order.
func jobLabels(job string) []attribute.KeyValue {
	if job == "" {
		return nil
	}
	var order string
	if i := strings.LastIndex(job, "-batch-"); i > 0 {
		order = job[:i]
	}
	return append(orderLabels(order), attribute.String(jobKey, job))
}

func labels(ctx context.Context) []attribute.KeyValue {
	l, _ := ctx.Value(labelsKey{}).([]attribute.KeyValue)
	return l
}

// labelSpans puts the context's labels on each span as it starts.
type labelSpans struct{}

func (labelSpans) OnStart(ctx context.Context, s sdktrace.ReadWriteSpan) {
	s.SetAttributes(labels(ctx)...)
}
func (labelSpans) OnEnd(sdktrace.ReadOnlySpan)      {}
func (labelSpans) Shutdown(context.Context) error   { return nil }
func (labelSpans) ForceFlush(context.Context) error { return nil }

// Start starts a span inside the trace that ctx is part of. Outside a trace it
// does nothing, which keeps out the page's refresh every 2 seconds. Call the
// func it returns when the work is done: an error marks the span as failed.
func Start(ctx context.Context, name string, attrs ...attribute.KeyValue) (context.Context, func(error)) {
	if !trace.SpanContextFromContext(ctx).IsValid() {
		return ctx, func(error) {}
	}
	ctx, span := otel.Tracer(scope).Start(ctx, name, trace.WithAttributes(attrs...))
	return ctx, func(err error) {
		if err != nil {
			span.SetStatus(codes.Error, err.Error())
		}
		span.End()
	}
}

// Inject adds the trace to a request's headers, so whoever gets it can carry
// the trace on.
func Inject(ctx context.Context, h http.Header) {
	propagation.TraceContext{}.Inject(ctx, propagation.HeaderCarrier(h))
}

// Handle starts a new trace for each request to h. It ignores any trace the
// caller sends, as the callers are the public, and keeps nothing about them.
func Handle(name string, h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, span := otel.Tracer(scope).Start(r.Context(), name, trace.WithNewRoot(), trace.WithSpanKind(trace.SpanKindServer))
		defer span.End()
		rec := &recorder{ResponseWriter: w, status: http.StatusOK}
		h.ServeHTTP(rec, r.WithContext(ctx))
		span.SetAttributes(attribute.Int("http.response.status_code", rec.status))
		if rec.status >= http.StatusInternalServerError {
			span.SetStatus(codes.Error, http.StatusText(rec.status))
		}
	})
}

// recorder remembers the status a handler answers with.
type recorder struct {
	http.ResponseWriter
	status int
}

func (r *recorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

// Unwrap lets http.ResponseController flush, which the chat's stream needs.
func (r *recorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

type podOnlyKey struct{}

// PodOnly keeps log lines made with ctx in the pod's own log. It's for what
// people type into the chat.
func PodOnly(ctx context.Context) context.Context {
	return context.WithValue(ctx, podOnlyKey{}, true)
}

// handler writes each log line to the pod's own log, and sends a copy with the
// order, job and trace it belongs to. The last three come from the context, so
// they need slog's Context functions.
type handler struct{ pod, sent slog.Handler }

func (h *handler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.pod.Enabled(ctx, level)
}

func (h *handler) Handle(ctx context.Context, r slog.Record) error {
	err := h.pod.Handle(ctx, r)
	if ctx.Value(podOnlyKey{}) != nil {
		return err
	}
	r = r.Clone()
	for _, l := range labels(ctx) {
		r.AddAttrs(slog.String(string(l.Key), l.Value.AsString()))
	}
	return errors.Join(err, h.sent.Handle(ctx, r))
}

func (h *handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &handler{h.pod.WithAttrs(attrs), h.sent.WithAttrs(attrs)}
}

func (h *handler) WithGroup(name string) slog.Handler {
	return &handler{h.pod.WithGroup(name), h.sent.WithGroup(name)}
}
