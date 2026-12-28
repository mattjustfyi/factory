// Package erp is the ERP section of the page: the order button. It stands in
// for an outside ERP system and is kept apart from the rest of the web app,
// so it could move into its own app later. Like an outside ERP, it only sends
// the order to Restate; the data hub does the rest.
package erp

import (
	"bytes"
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/mattjustfyi/factory/internal/graph"
	"github.com/mattjustfyi/factory/internal/telemetry"
)

// An order is 1,000 loaves.
const orderLoaves = 1000

// queueLimit is how many unfinished orders there can be: one being made and 3
// waiting. Held orders don't count, or a shortage would block the button.
const queueLimit = 4

// countTimeout is how long the button waits for the graph before it sends the
// order without counting.
const countTimeout = 2 * time.Second

//go:embed unfinished.graphql
var unfinishedQuery string

// Querier runs a GraphQL query. *graph.Client is one.
type Querier interface {
	Do(ctx context.Context, query string, vars map[string]any, out any) error
}

// tailChars are the characters of an order ID's random tail.
const tailChars = "abcdefghijklmnopqrstuvwxyz0123456789"

// source labels the order, so Dgraph's audit log shows it came from here.
const source = "page-erp"

// sendTimeout is how long one try waits for Restate to answer.
const sendTimeout = 5 * time.Second

// Orders sends orders to Restate.
type Orders struct {
	graph   Querier
	restate string
	client  *http.Client
	now     func() time.Time
	tail    func() string
}

// New returns Orders that send to Restate at restateURL, such as
// http://restate:8080, and count unfinished orders in graph.
func New(restateURL string, graph Querier) *Orders {
	return &Orders{
		graph:   graph,
		restate: strings.TrimSuffix(restateURL, "/"),
		client:  &http.Client{Timeout: sendTimeout},
		now:     time.Now,
		tail:    randomTail,
	}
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

// Place sends a new order to Restate and returns its ID once Restate has
// accepted it. The data hub may not have written it to the graph yet.
//
// If Restate doesn't answer, Place tries once more. It may have got the first
// try, so both carry the order ID as their idempotency key, and Restate runs
// the order only once.
func (o *Orders) Place(ctx context.Context) (string, error) {
	id := NewID(o.now(), o.tail())
	ctx = telemetry.WithOrder(ctx, id)
	res, err := o.send(ctx, id)
	// No point trying again if the caller has gone, such as a closed browser.
	if err != nil && ctx.Err() == nil {
		res, err = o.send(ctx, id)
	}
	if err != nil {
		return "", fmt.Errorf("send order %s: %w", id, err)
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		body, _ := io.ReadAll(io.LimitReader(res.Body, 1024))
		return "", fmt.Errorf("send order %s: Restate answered %s: %s", id, res.Status, body)
	}
	return id, nil
}

// send starts the order's handler in the data hub, without waiting for it to
// run (https://docs.restate.dev/services/invocation/http).
func (o *Orders) send(ctx context.Context, id string) (_ *http.Response, err error) {
	ctx, end := telemetry.Start(ctx, "send order to Restate")
	defer func() { end(err) }()

	body, err := json.Marshal(map[string]int{"quantity": orderLoaves})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		o.restate+"/restate/send/Order/"+id+"/Start", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", id)
	req.Header.Set(graph.SourceHeader, source)
	telemetry.Inject(ctx, req.Header)
	return o.client.Do(req)
}

// queueFull reports whether there's no room for another order. The limit is
// there because the button is public, so it's checked here, not in the data
// hub. It can be passed: presses in the same moment each see the same count,
// and if the graph can't be read the order goes through, for the rate limit to
// hold back.
func (o *Orders) queueFull(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, countTimeout)
	defer cancel()
	var data struct {
		Unfinished []struct {
			ID string `json:"id"`
		} `json:"unfinished"`
	}
	if err := o.graph.Do(ctx, unfinishedQuery, map[string]any{"limit": queueLimit}, &data); err != nil {
		slog.WarnContext(ctx, "count unfinished orders; sending anyway", "err", err)
		return false
	}
	return len(data.Unfinished) >= queueLimit
}

// Handler serves POST /api/erp/orders: the order button. It takes no input
// and returns the new order's ID, with 202: sent, but not yet in the graph.
// With the queue full it sends nothing and answers 409.
func (o *Orders) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if o.queueFull(r.Context()) {
			http.Error(w, "queue full", http.StatusConflict)
			return
		}
		id, err := o.Place(r.Context())
		if err != nil {
			// The detail goes to the log, not to the public page.
			slog.ErrorContext(r.Context(), "place order", "err", err)
			http.Error(w, "couldn't send the order", http.StatusBadGateway)
			return
		}
		slog.InfoContext(telemetry.WithOrder(r.Context(), id), "order sent", "id", id)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusAccepted)
		json.NewEncoder(w).Encode(map[string]string{"id": id})
	})
}
