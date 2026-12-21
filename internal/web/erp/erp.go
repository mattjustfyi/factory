// Package erp is the ERP section of the page: the order button. It stands in
// for an outside ERP system and is kept apart from the rest of the web app,
// so it could move into its own app later.
package erp

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/mattjustfyi/factory/internal/graph"
)

//go:embed order.graphql
var orderMutation string

// An order is 1,000 loaves, split into 10 batches of 100.
const (
	orderLoaves = 1000
	batchLoaves = 100
	batches     = orderLoaves / batchLoaves
)

// The work masters each batch's two job orders point at.
const (
	mixWorkMaster  = "mix-dough"
	bakeWorkMaster = "bake-bread"
)

// tailChars are the characters of an order ID's random tail.
const tailChars = "abcdefghijklmnopqrstuvwxyz0123456789"

// Querier runs a GraphQL query or mutation. *graph.Client is one.
type Querier interface {
	Do(ctx context.Context, query string, vars map[string]any, out any) error
}

var _ Querier = (*graph.Client)(nil)

// Orders places orders in the graph.
type Orders struct {
	graph Querier
	now   func() time.Time
	tail  func() string
}

// New returns Orders that write to g.
func New(g Querier) *Orders {
	return &Orders{graph: g, now: time.Now, tail: randomTail}
}

// randomTail returns 4 random letters and digits.
func randomTail() string {
	b := make([]byte, 4)
	rand.Read(b)
	for i := range b {
		b[i] = tailChars[int(b[i])%len(tailChars)]
	}
	return string(b)
}

// NewID returns an order ID from the time, in UTC to the millisecond, and a random
// tail, such as order-20261220-142501.042-k3f9. IDs sort by time, even for
// orders made in the same second.
func NewID(t time.Time, tail string) string {
	return "order-" + t.UTC().Format("20060102-150405.000") + "-" + tail
}

// OrderInput is the nested input for one order: the operations request, its
// work requests (batches) and each batch's mix and bake job orders, all
// waiting.
func OrderInput(id string) map[string]any {
	workRequests := make([]map[string]any, batches)
	for i := range workRequests {
		batchID := fmt.Sprintf("%s-batch-%02d", id, i+1)
		workRequests[i] = map[string]any{
			"id":       batchID,
			"label":    fmt.Sprintf("Batch %d", i+1),
			"quantity": batchLoaves,
			"jobOrders": []map[string]any{
				jobOrder(batchID+"-mix", mixWorkMaster),
				jobOrder(batchID+"-bake", bakeWorkMaster),
			},
		}
	}
	return map[string]any{
		"id":           id,
		"label":        "1,000 loaves",
		"quantity":     orderLoaves,
		"requestState": "Waiting",
		"workRequests": workRequests,
	}
}

func jobOrder(id, workMaster string) map[string]any {
	return map[string]any{
		"id":             id,
		"workMaster":     map[string]any{"id": workMaster},
		"quantity":       batchLoaves,
		"dispatchStatus": "Waiting",
	}
}

// Place writes a new order and returns its ID. If Dgraph says the ID is
// taken, Place tries once more with a new random tail.
func (o *Orders) Place(ctx context.Context) (string, error) {
	var err error
	for range 2 {
		id := NewID(o.now(), o.tail())
		err = o.graph.Do(ctx, orderMutation, map[string]any{"order": OrderInput(id)}, nil)
		if err == nil {
			return id, nil
		}
		if !idTaken(err) {
			return "", err
		}
	}
	return "", err
}

// idTaken reports whether err is Dgraph saying an ID already exists.
func idTaken(err error) bool {
	var gqlErrs graph.Errors
	return errors.As(err, &gqlErrs) && strings.Contains(err.Error(), "already exists")
}

// Handler serves POST /api/erp/orders: the order button. It takes no input
// and returns the new order's ID.
func (o *Orders) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, err := o.Place(r.Context())
		if err != nil {
			// The detail goes to the log, not to the public page.
			slog.Error("place order", "err", err)
			http.Error(w, "couldn't place the order", http.StatusBadGateway)
			return
		}
		slog.Info("order placed", "id", id)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(map[string]string{"id": id})
	})
}
