// Package hub is the data hub section of the page: it reads the machines and
// orders from the graph and serves them to the page as plain JSON.
package hub

import (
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
	Machines []Machine     `json:"machines"`
	Order    *Order        `json:"order"`
	Earlier  []OrderSketch `json:"earlierOrders"`
}

// Machine is one machine and its current readings, by property label, such
// as "state": "idle".
type Machine struct {
	ID         string            `json:"id"`
	Label      string            `json:"label"`
	Class      string            `json:"class"`
	Properties map[string]string `json:"properties"`
}

// Order is the newest order in full.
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
}

// OrderSketch is an earlier order: just enough to list it.
type OrderSketch struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	State string `json:"state"`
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
	Newest []struct {
		ID           string `json:"id"`
		Label        string `json:"label"`
		Quantity     int    `json:"quantity"`
		RequestState string `json:"requestState"`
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
			} `json:"jobOrders"`
		} `json:"workRequests"`
	} `json:"newest"`
	Earlier []struct {
		ID           string `json:"id"`
		Label        string `json:"label"`
		RequestState string `json:"requestState"`
	} `json:"earlier"`
}

// ReadState runs the state query and reshapes its result for the page.
func ReadState(ctx context.Context, q Querier) (State, error) {
	var data stateData
	if err := q.Do(ctx, stateQuery, nil, &data); err != nil {
		return State{}, err
	}

	// Empty lists, not null, so the page needn't check.
	state := State{Machines: []Machine{}, Earlier: []OrderSketch{}}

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

	if len(data.Newest) > 0 {
		n := data.Newest[0]
		order := &Order{ID: n.ID, Label: n.Label, Quantity: n.Quantity, State: n.RequestState, Batches: []Batch{}}
		for _, wr := range n.WorkRequests {
			batch := Batch{ID: wr.ID, Label: wr.Label, Quantity: wr.Quantity, Jobs: []Job{}}
			var mix, bake string
			for _, jo := range wr.JobOrders {
				batch.Jobs = append(batch.Jobs, Job{ID: jo.ID, WorkMaster: jo.WorkMaster.ID, Status: jo.DispatchStatus})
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
		state.Order = order
	}

	for _, e := range data.Earlier {
		state.Earlier = append(state.Earlier, OrderSketch{ID: e.ID, Label: e.Label, State: e.RequestState})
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
			slog.Error("read state", "err", err)
			http.Error(w, "couldn't read the graph", http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		json.NewEncoder(w).Encode(state)
	})
}
