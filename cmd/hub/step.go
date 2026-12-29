package main

import (
	"context"
	"log/slog"

	restate "github.com/restatedev/sdk-go"
	"go.opentelemetry.io/otel/attribute"

	"github.com/mattjustfyi/factory/internal/graph"
	"github.com/mattjustfyi/factory/internal/telemetry"
)

// step runs fn as a recorded step called name, inside a span. Restate skips a
// step that has already finished when it retries a run, so each span is one
// time that fn really ran.
func step[T any](ctx restate.ObjectContext, name string, fn func(restate.RunContext) (T, error)) (T, error) {
	out, err := restate.Run(ctx, func(rc restate.RunContext) (T, error) {
		return traced(rc, name, fn)
	}, restate.WithName(name))
	// Not "return out, err": err is another type of error.
	if err != nil {
		return out, err
	}
	return out, nil
}

// traced runs fn inside a span called name.
func traced[T any](rc restate.RunContext, name string, fn func(restate.RunContext) (T, error)) (T, error) {
	ctx, end := telemetry.Start(rc, name,
		attribute.String("restate.run.name", name),
		attribute.String("restate.invocation.id", rc.Request().ID))
	out, err := fn(stepContext{ctx, rc})
	if err != nil {
		// The SDK logs this too, but without the order.
		slog.WarnContext(ctx, "step failed", "step", name, "err", err)
	}
	end(err)
	return out, err
}

// stepVoid is step for a step with no result.
func stepVoid(ctx restate.ObjectContext, name string, fn func(restate.RunContext) error) error {
	_, err := step(ctx, name, func(rc restate.RunContext) (restate.Void, error) {
		return restate.Void{}, fn(rc)
	})
	return err
}

// stepContext is a step's context with its span in it.
type stepContext struct {
	context.Context
	rc restate.RunContext
}

func (c stepContext) Log() *slog.Logger         { return c.rc.Log() }
func (c stepContext) Request() *restate.Request { return c.rc.Request() }

// aboutOrder labels the spans and log lines made with ctx with an order's ID.
func aboutOrder(ctx restate.ObjectContext, order string) restate.ObjectContext {
	return restate.WrapContext(ctx, telemetry.WithOrder(ctx, order))
}

// changing says, for the audit trail, which handler makes the changes made with
// ctx, why, and for which job, if any.
func changing(ctx restate.ObjectContext, handler, because, job string) restate.ObjectContext {
	return restate.WrapContext(ctx, graph.WithNote(ctx, graph.Note{Service: "hub", By: handler, Because: because, Job: job}))
}

// aboutJob labels them with a job's ID, and its order's.
func aboutJob(ctx restate.ObjectContext, job string) restate.ObjectContext {
	return restate.WrapContext(ctx, telemetry.WithJob(ctx, job))
}
