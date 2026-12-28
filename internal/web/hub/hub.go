// Package hub is the data hub section of the page: it reads the machines and
// orders from the graph and serves them to the page as plain JSON.
package hub

import (
	"cmp"
	"context"
	_ "embed"
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/mattjustfyi/factory/internal/graph"
)

//go:embed state.graphql
var stateQuery string

// The work masters a batch's two job orders point at.
const (
	mixWorkMaster  = "mix-dough"
	bakeWorkMaster = "bake-bread"
)

// Querier runs a GraphQL query. *graph.Client is one.
type Querier interface {
	Do(ctx context.Context, query string, vars map[string]any, out any) error
}

var _ Querier = (*graph.Client)(nil)

// State is what GET /api/state returns.
type State struct {
	Machines []Machine `json:"machines"`
	// Order is the one being made, or the last one finished if none is.
	Order *Order `json:"order"`
	// Waiting are the orders queued behind it, next first.
	Waiting []OrderSketch `json:"waitingOrders"`
	// Past are finished and held orders, newest first, without Order.
	Past []OrderSketch `json:"pastOrders"`
	// Newest is the order received last, for the ERP.
	Newest *OrderSketch `json:"newestOrder"`
}

// pastShown is how many past orders the page lists.
const pastShown = 10

// Machine is one machine and its current readings, by property label, such
// as "state": "idle".
type Machine struct {
	ID         string            `json:"id"`
	Label      string            `json:"label"`
	Class      string            `json:"class"`
	Properties map[string]string `json:"properties"`
}

// Order is one order in full.
type Order struct {
	ID       string  `json:"id"`
	Label    string  `json:"label"`
	Quantity int     `json:"quantity"`
	State    string  `json:"state"`
	Batches  []Batch `json:"batches"`
}

// Batch is one of an order's batches, with its progress worked out from its
// job orders.
type Batch struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Quantity int    `json:"quantity"`
	Progress string `json:"progress"`
	Jobs     []Job  `json:"jobs"`
}

// Job is one of a batch's job orders.
type Job struct {
	ID         string `json:"id"`
	WorkMaster string `json:"workMaster"`
	Status     string `json:"status"`
	// Machine is the label of the machine it was sent to, if it has been.
	Machine string `json:"machine,omitempty"`
	// Problem is what the hub found wrong with an unfinished job: Late, Stuck
	// or NotResponding.
	Problem string `json:"problem,omitempty"`
}

// OrderSketch is just enough of an order to list it.
type OrderSketch struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Quantity int    `json:"quantity"`
	State    string `json:"state"`
}

// The shape of the state query's data, as Dgraph returns it.
type stateData struct {
	Machines []struct {
		ID             string `json:"id"`
		Label          string `json:"label"`
		EquipmentClass *struct {
			ID string `json:"id"`
		} `json:"equipmentClass"`
		Properties []struct {
			ClassProperty struct {
				Label string `json:"label"`
			} `json:"classProperty"`
			Value string `json:"value"`
		} `json:"properties"`
	} `json:"machines"`
	Running  []orderData  `json:"running"`
	Next     []orderData  `json:"next"`
	Finished []orderData  `json:"finished"`
	Waiting  []sketchData `json:"waiting"`
	Past     []sketchData `json:"past"`
	Newest   []sketchData `json:"newest"`
}

type sketchData struct {
	ID           string `json:"id"`
	Label        string `json:"label"`
	Quantity     int    `json:"quantity"`
	RequestState string `json:"requestState"`
}

func (s sketchData) sketch() OrderSketch {
	return OrderSketch{ID: s.ID, Label: s.Label, Quantity: s.Quantity, State: s.RequestState}
}

type orderData struct {
	sketchData
	WorkRequests []struct {
		ID        string `json:"id"`
		Label     string `json:"label"`
		Quantity  int    `json:"quantity"`
		JobOrders []struct {
			ID         string `json:"id"`
			WorkMaster struct {
				ID string `json:"id"`
			} `json:"workMaster"`
			DispatchStatus string `json:"dispatchStatus"`
			Problem        string `json:"problem"`
			Equipment      *struct {
				ID    string `json:"id"`
				Label string `json:"label"`
			} `json:"equipment"`
		} `json:"jobOrders"`
	} `json:"workRequests"`
}

func (n orderData) order() *Order {
	order := &Order{ID: n.ID, Label: n.Label, Quantity: n.Quantity, State: n.RequestState, Batches: []Batch{}}
	for _, wr := range n.WorkRequests {
		batch := Batch{ID: wr.ID, Label: wr.Label, Quantity: wr.Quantity, Jobs: []Job{}}
		var mix, bake string
		for _, jo := range wr.JobOrders {
			job := Job{ID: jo.ID, WorkMaster: jo.WorkMaster.ID, Status: jo.DispatchStatus}
			if jo.Equipment != nil {
				job.Machine = cmp.Or(jo.Equipment.Label, jo.Equipment.ID)
			}
			// A mark left on a finished job means nothing.
			if jo.DispatchStatus != "Completed" {
				job.Problem = jo.Problem
			}
			batch.Jobs = append(batch.Jobs, job)
			switch jo.WorkMaster.ID {
			case mixWorkMaster:
				mix = jo.DispatchStatus
			case bakeWorkMaster:
				bake = jo.DispatchStatus
			}
		}
		batch.Progress = Progress(mix, bake)
		order.Batches = append(order.Batches, batch)
	}
	return order
}

// ReadState runs the state query and reshapes its result for the page.
func ReadState(ctx context.Context, q Querier) (State, error) {
	var data stateData
	if err := q.Do(ctx, stateQuery, nil, &data); err != nil {
		return State{}, err
	}

	// Empty lists, not null, so the page needn't check.
	state := State{Machines: []Machine{}, Waiting: []OrderSketch{}, Past: []OrderSketch{}}

	for _, m := range data.Machines {
		machine := Machine{ID: m.ID, Label: m.Label, Properties: map[string]string{}}
		if m.EquipmentClass != nil {
			machine.Class = m.EquipmentClass.ID
		}
		for _, p := range m.Properties {
			machine.Properties[p.ClassProperty.Label] = p.Value
		}
		state.Machines = append(state.Machines, machine)
	}

	for _, orders := range [][]orderData{data.Running, data.Next, data.Finished} {
		if len(orders) > 0 {
			state.Order = orders[0].order()
			break
		}
	}
	shown := func(id string) bool { return state.Order != nil && state.Order.ID == id }

	for _, w := range data.Waiting {
		if !shown(w.ID) {
			state.Waiting = append(state.Waiting, w.sketch())
		}
	}
	for _, p := range data.Past {
		if !shown(p.ID) && len(state.Past) < pastShown {
			state.Past = append(state.Past, p.sketch())
		}
	}
	if len(data.Newest) > 0 {
		newest := data.Newest[0].sketch()
		state.Newest = &newest
	}
	return state, nil
}

// Progress works out a batch's progress from the dispatch status of its mix
// and bake job orders: waiting, mixing, mixed, baking or done.
func Progress(mix, bake string) string {
	switch {
	case bake == "Completed":
		return "done"
	case bake == "Running":
		return "baking"
	case mix == "Completed":
		return "mixed"
	case mix == "Running":
		return "mixing"
	default:
		return "waiting"
	}
}

// StateHandler serves GET /api/state.
func StateHandler(q Querier) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		state, err := ReadState(r.Context(), q)
		if err != nil {
			// The detail goes to the log, not to the public page.
			slog.ErrorContext(r.Context(), "read state", "err", err)
			http.Error(w, "couldn't read the graph", http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		json.NewEncoder(w).Encode(state)
	})
}
