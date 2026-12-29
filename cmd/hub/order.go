package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	restate "github.com/restatedev/sdk-go"

	"github.com/mattjustfyi/factory/internal/graph"
	"github.com/mattjustfyi/factory/internal/workflows"
)

// Order is the Restate virtual object for order-level work. Its key is the
// order ID, so each order has one thing happening to it at a time. The type
// and method names are the names Restate calls it by.
type Order struct {
	service *workflows.Service
}

// StartRequest is what the ERP sends: how much to make, not how.
type StartRequest struct {
	Quantity int `json:"quantity"`
}

// labelled is a step's context, with the label the call came with, if any, on
// the step's requests to the graph.
func labelled(rc restate.RunContext) context.Context {
	return graph.WithSource(rc, rc.Request().Headers.Get(strings.ToLower(graph.SourceHeader)))
}

// Start checks there's enough stock for a new order, writes it to the graph,
// split into batches and jobs, or held, and asks for the mixer's next job. Each
// is a recorded step, so a retry carries on from the last one finished.
func (o *Order) Start(ctx restate.ObjectContext, req StartRequest) error {
	id := restate.Key(ctx)
	ctx = aboutOrder(ctx, id)
	// A step of its own, taken before the graph is needed: orders that waited
	// for the graph to come back keep the time they arrived.
	received, err := step(ctx, "received", func(restate.RunContext) (time.Time, error) {
		return time.Now().UTC(), nil
	})
	if err != nil {
		return err
	}
	order, err := step(ctx, "read", func(rc restate.RunContext) (workflows.Order, error) {
		return o.read(labelled(rc), id, req)
	})
	if err != nil {
		return err
	}
	if order.Exists {
		ctx.Log().InfoContext(ctx, "order already in the graph", "order", id)
		return nil
	}
	order.ReceivedAt = received
	because := "new order"
	if order.Held() {
		because = "new order, but not enough stock"
	}
	ctx = changing(ctx, "Start", because, "")
	err = stepVoid(ctx, "write", func(rc restate.RunContext) error {
		return o.service.Write(labelled(rc), order)
	})
	if err != nil {
		return err
	}
	if order.Held() {
		ctx.Log().WarnContext(ctx, "order held: not enough stock", "order", id, "shortages", order.Shortages)
		return nil
	}
	ctx.Log().InfoContext(ctx, "order split", "order", id, "quantity", order.Quantity)
	// A one-way send: Restate delivers it, and this order doesn't wait.
	restate.ObjectSend(ctx, "Machine", order.Mixer, "StartNext").Send(restate.Void{})
	return nil
}

// Complete marks the order completed once every batch is done, then asks the
// mixer for the next order's first job. The oven asks for this after each batch
// it bakes.
func (o *Order) Complete(ctx restate.ObjectContext) error {
	id := restate.Key(ctx)
	ctx = aboutOrder(ctx, id)
	done, err := step(ctx, "read", func(rc restate.RunContext) (workflows.Completion, error) {
		return o.service.ReadCompletion(rc, id)
	})
	if err != nil {
		return err
	}
	if done.Skip != "" {
		ctx.Log().InfoContext(ctx, "order not completed", "order", id, "reason", done.Skip)
		return nil
	}
	ctx = changing(ctx, "Complete", "every batch is done", "")
	err = stepVoid(ctx, "completed", func(rc restate.RunContext) error {
		return o.service.CompleteOrder(rc, id)
	})
	if err != nil {
		return err
	}
	// Where an ERP would hear that the order is made.
	ctx.Log().InfoContext(ctx, done.Label+" done", "order", id)
	for _, mixer := range done.Mixers {
		startNext(ctx, mixer)
	}
	return nil
}

// read makes an order that can never be started a terminal error, so Restate
// gives up on it. Any other error is left for Restate to retry.
func (o *Order) read(ctx context.Context, id string, req StartRequest) (workflows.Order, error) {
	order, err := o.service.Read(ctx, id, req.Quantity)
	if errors.Is(err, workflows.ErrBadOrder) {
		slog.WarnContext(ctx, "order refused", "order", id, "err", err)
		return order, restate.ToTerminalError(err, restate.WithErrorCode(http.StatusBadRequest))
	}
	return order, err
}
