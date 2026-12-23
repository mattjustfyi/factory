package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	restate "github.com/restatedev/sdk-go"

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

// Start checks there's enough stock for a new order and writes it to the
// graph, split into batches and jobs, or held. Reading and writing are each a
// recorded step, so a write that is tried again doesn't check the stock again.
func (o *Order) Start(ctx restate.ObjectContext, req StartRequest) error {
	id := restate.Key(ctx)
	order, err := restate.Run(ctx, func(rc restate.RunContext) (workflows.Order, error) {
		return o.read(rc, id, req)
	}, restate.WithName("read"))
	if err != nil {
		return err
	}
	if order.Exists {
		ctx.Log().Info("order already in the graph", "order", id)
		return nil
	}
	err = restate.RunVoid(ctx, func(rc restate.RunContext) error {
		return o.service.Write(rc, order)
	}, restate.WithName("write"))
	if err != nil {
		return err
	}
	if order.Held() {
		ctx.Log().Warn("order held: not enough stock", "order", id, "shortages", order.Shortages)
		return nil
	}
	ctx.Log().Info("order split", "order", id, "quantity", order.Quantity)
	return nil
}

// read makes an order that can never be started a terminal error, so Restate
// gives up on it. Any other error is left for Restate to retry.
func (o *Order) read(ctx context.Context, id string, req StartRequest) (workflows.Order, error) {
	order, err := o.service.Read(ctx, id, req.Quantity)
	if errors.Is(err, workflows.ErrBadOrder) {
		slog.Warn("order refused", "order", id, "err", err)
		return order, restate.ToTerminalError(err, restate.WithErrorCode(http.StatusBadRequest))
	}
	return order, err
}
