package graph

import (
	"context"
	"encoding/json"
	"time"

	"go.opentelemetry.io/otel/trace"
)

// Note says who made a change to the graph, and why. It's saved in the same
// mutation as the change, in a changeNote field, so the two are committed
// together. That's how the audit trail (internal/audit) matches them.
//
// Audit records are never deleted, so a note must never hold personal details
// or anything a person typed.
type Note struct {
	Service string `json:"service"`           // hub, chatbot or script
	By      string `json:"by"`                // the handler, or the chat's role
	Because string `json:"because,omitempty"` // what set it off, in plain words
	Job     string `json:"job,omitempty"`     // the job it was for
	Source  string `json:"source,omitempty"`  // the request's label, as in WithSource
	Trace   string `json:"trace,omitempty"`   // the trace that made the change
	At      string `json:"at,omitempty"`      // when it was sent, in UTC
}

type noteKey struct{}

// WithNote says who is making the changes made with ctx, and why.
func WithNote(ctx context.Context, n Note) context.Context {
	return context.WithValue(ctx, noteKey{}, n)
}

// ChangeNote is the value for a change's changeNote field: ctx's note, with the
// source, the trace and the time filled in. Every mutation needs one, on at
// least one of the records it changes. Dgraph commits each mutation in a
// request separately, so each of those needs its own.
func ChangeNote(ctx context.Context) string {
	n, _ := ctx.Value(noteKey{}).(Note)
	n.Source, _ = ctx.Value(sourceKey{}).(string)
	if span := trace.SpanContextFromContext(ctx); span.HasTraceID() {
		n.Trace = span.TraceID().String()
	}
	n.At = time.Now().UTC().Format(time.RFC3339Nano)
	b, _ := json.Marshal(n) // only strings, so it can't fail
	return string(b)
}
