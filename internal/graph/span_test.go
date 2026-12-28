package graph

import (
	"context"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

// Dgraph answers 200 to a query that failed, so the client has to mark the span
// itself. No span may hold a password, a token or a variable.
func TestSpans(t *testing.T) {
	spans := tracetest.NewSpanRecorder()
	before := otel.GetTracerProvider()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans)))
	t.Cleanup(func() { otel.SetTracerProvider(before) })

	f := newFakeDgraph(t)
	c := New(f.URL, "hub", "right")
	if err := c.Do(context.Background(), "refresh", nil, nil); err != nil {
		t.Fatal(err)
	}
	if n := len(spans.Ended()); n != 0 {
		t.Fatalf("%d spans outside a trace", n)
	}

	ctx, root := otel.Tracer("test").Start(WithSource(context.Background(), "page-erp"), "root")
	defer root.End()
	f.answer = func(string, map[string]any) string {
		return `{"data": null, "errors": [{"message": "PermissionDenied"}]}`
	}
	_ = c.Do(ctx, "query { x }", map[string]any{"v": "secret-variable"}, nil)
	_ = New(f.URL, "hub", "wrong-password").Do(ctx, "query { x }", nil, nil)

	ended := spans.Ended()
	if len(ended) != 2 {
		t.Fatalf("%d spans, want 2", len(ended))
	}
	for _, s := range ended {
		if s.Status().Code != codes.Error {
			t.Errorf("status = %+v", s.Status())
		}
		text := s.Status().Description
		attrs := map[string]string{}
		for _, a := range s.Attributes() {
			attrs[string(a.Key)] = a.Value.Emit()
			text += " " + a.Value.Emit()
		}
		if attrs["db.query.text"] != "query { x }" || attrs["factory.user"] != "hub" || attrs["factory.source"] != "page-erp" {
			t.Errorf("attributes = %v", attrs)
		}
		for _, private := range []string{"secret-variable", "wrong-password", "token-"} {
			if strings.Contains(text, private) {
				t.Errorf("span holds %q: %s", private, text)
			}
		}
	}
}
