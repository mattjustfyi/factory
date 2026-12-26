package workflows

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"testing"
)

// orderGraph holds orders by ID, answering the completion and next job queries
// and completing an order as Dgraph would.
type orderGraph struct {
	ids    []string // oldest first
	orders map[string]*openOrder
}

func (f *orderGraph) Do(_ context.Context, query string, vars map[string]any, out any) error {
	var data any
	switch query {
	case completionQuery:
		var found any
		if o := f.orders[vars["order"].(string)]; o != nil {
			found = map[string]any{"label": "200 loaves", "requestState": o.RequestState, "workRequests": o.WorkRequests}
		}
		data = map[string]any{"order": found}
	case orderCompletedMutation:
		if o := f.orders[vars["order"].(string)]; o.RequestState == "Waiting" || o.RequestState == "Running" {
			o.RequestState = "Completed"
		}
		return nil
	case nextQuery:
		var open []openOrder
		for _, id := range f.ids {
			if o := f.orders[id]; o.RequestState == "Waiting" || o.RequestState == "Running" {
				open = append(open, *o)
			}
		}
		data = map[string]any{
			"machine": map[string]any{"equipmentClass": reference{"mixer"}, "parent": reference{"line-1"}},
			"orders":  open,
		}
	default:
		return fmt.Errorf("unexpected query: %s", query)
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}

func baked(order string, n int) batch {
	return twoJobs(order, n, "Completed", "mixer-1", "Completed", "oven-1")
}

func TestReadCompletion(t *testing.T) {
	ready := Completion{Label: "200 loaves", Mixers: []string{"mixer-1"}}
	for _, tt := range []struct {
		name  string
		order openOrder
		want  Completion
	}{
		{name: "a batch still going", want: Completion{Skip: skipBatches},
			order: order("Running", baked("a", 1), twoJobs("a", 2, "Completed", "mixer-1", "Running", "oven-1"))},
		{name: "last batch", order: order("Running", baked("a", 1), baked("a", 2)), want: ready},
		// The "running" messages can all be lost before the last one finishes.
		{name: "still waiting, all done", order: order("Waiting", baked("a", 1)), want: ready},
		{name: "already completed", order: order("Completed", baked("a", 1)), want: Completion{Skip: skipCompleted}},
		{name: "held, with no batches", order: order("Held"), want: Completion{Skip: skipHeld}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			g := &orderGraph{orders: map[string]*openOrder{"a": &tt.order}}
			got, err := New(g).ReadCompletion(context.Background(), "a")
			if err != nil || !reflect.DeepEqual(got, tt.want) {
				t.Errorf("ReadCompletion = %+v, %v, want %+v", got, err, tt.want)
			}
		})
	}

	got, err := New(&orderGraph{}).ReadCompletion(context.Background(), "a")
	if err != nil || got.Skip != skipNoOrder {
		t.Errorf("unknown order: %+v, %v", got, err)
	}
}

func TestNextOrderStarts(t *testing.T) {
	ctx := context.Background()
	first, second := order("Running", baked("a", 1)), order("Waiting", untouched("b", 1))
	s := New(&orderGraph{ids: []string{"a", "b"}, orders: map[string]*openOrder{"a": &first, "b": &second}})

	if job, err := s.Next(ctx, "mixer-1"); err != nil || job != (Job{}) {
		t.Fatalf("before completing, Next = %+v, %v, want none", job, err)
	}
	if err := s.CompleteOrder(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	want := Job{ID: "b-batch-01-mix", Equipment: "mixer-1"}
	if job, err := s.Next(ctx, "mixer-1"); err != nil || job != want {
		t.Errorf("after completing, Next = %+v, %v, want %+v", job, err, want)
	}
}

func TestCompleteGraphDown(t *testing.T) {
	down := errors.New("connection refused")
	s := New(&jobGraph{err: down})
	if _, err := s.ReadCompletion(context.Background(), "a"); !errors.Is(err, down) {
		t.Errorf("ReadCompletion: %v", err)
	}
	if err := s.CompleteOrder(context.Background(), "a"); !errors.Is(err, down) {
		t.Errorf("CompleteOrder: %v", err)
	}
}
