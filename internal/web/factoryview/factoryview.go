// Package factoryview serves the factory view tab: what its drawing shows, and
// what a batch was made from. It reads the graph and answers in the words the
// people in the factory use (batch, dough, ingredients), not ISA-95's.
package factoryview

import (
	"cmp"
	"context"
	_ "embed"
	"encoding/json"
	"log/slog"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

//go:embed state.graphql
var stateQuery string

//go:embed trace.graphql
var traceQuery string

// shownLines are the production lines on the drawing. Add line-2 here once
// it's switched on.
var shownLines = []string{"line-1"}

// The work masters a batch's two jobs point at.
const (
	mixWorkMaster  = "mix-dough"
	bakeWorkMaster = "bake-bread"
)

// jobSeconds is how long a job should take, as the machine simulators have it.
const jobSeconds = 5

// orderLoaves is the size of an order, to say how many more the ingredients
// left would cover.
const orderLoaves = 1000

// Querier runs a GraphQL query. *graph.Client is one.
type Querier interface {
	Do(ctx context.Context, query string, vars map[string]any, out any) error
}

// State is what GET /api/factory-view/state returns.
type State struct {
	Lines []Line `json:"lines"`
	// Order is the one being made, or the last one finished if none is.
	Order *Order `json:"order"`
	// Behind are the names of the orders waiting behind it, next first.
	Behind []string `json:"behind"`
	// Held is the name of the order placed last, if there weren't enough
	// ingredients to start it.
	Held        string       `json:"held,omitempty"`
	Ingredients []Ingredient `json:"ingredients"`
	JobSeconds  int          `json:"jobSeconds"`
}

// Line is a production line and its machines, in the order a batch visits them.
type Line struct {
	ID       string    `json:"id"`
	Label    string    `json:"label"`
	Machines []Machine `json:"machines"`
}

// Machine is one machine and the job it has, if any.
type Machine struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Kind  string `json:"kind"`
	State string `json:"state"`
	Job   *Job   `json:"job"`
}

// Job is an unfinished job that was sent to a machine.
type Job struct {
	ID    string `json:"id"`
	Batch int    `json:"batch"`
	// RunningFor is how many seconds ago the machine started it, or nil if it
	// hasn't said it has. It's worked out here, as the clock of the device
	// showing the page may be off.
	RunningFor *float64 `json:"runningFor"`
	// Problem is what the hub found wrong: Late, Stuck or NotResponding.
	Problem string `json:"problem,omitempty"`
}

// Order is one order and its batches.
type Order struct {
	Name     string  `json:"name"`
	Loaves   int     `json:"loaves"`
	Finished int     `json:"finished"`
	Batches  []Batch `json:"batches"`
}

// Batch is one of an order's batches and where it is: waiting, mixing, dough,
// baking or finished. Line is empty until it has been on a machine.
type Batch struct {
	ID     string `json:"id"`
	Number int    `json:"number"`
	Place  string `json:"place"`
	Line   string `json:"line,omitempty"`
}

// Ingredient is how much is left of one ingredient, and how many more orders
// that covers.
type Ingredient struct {
	ID     string  `json:"id"`
	Label  string  `json:"label"`
	Left   float64 `json:"left"`
	Unit   string  `json:"unit"`
	Orders int     `json:"orders"`
}

// The shape of the state query's data, as Dgraph returns it.
type stateData struct {
	Lines []struct {
		ID       string `json:"id"`
		Label    string `json:"label"`
		Children []struct {
			ID             string     `json:"id"`
			Label          string     `json:"label"`
			EquipmentClass *reference `json:"equipmentClass"`
			Properties     []struct {
				ClassProperty struct {
					Label string `json:"label"`
				} `json:"classProperty"`
				Value string `json:"value"`
			} `json:"properties"`
		} `json:"children"`
	} `json:"lines"`
	Running  []orderData `json:"running"`
	Waiting  []orderData `json:"waiting"`
	Finished []orderData `json:"finished"`
	Newest   []struct {
		ID           string `json:"id"`
		RequestState string `json:"requestState"`
	} `json:"newest"`
	Mix *struct {
		MaterialSpecifications []struct {
			Quantity           float64 `json:"quantity"`
			UnitOfMeasure      string  `json:"unitOfMeasure"`
			MaterialDefinition struct {
				ID    string `json:"id"`
				Label string `json:"label"`
				Lots  []struct {
					Quantity float64 `json:"quantity"`
				} `json:"lots"`
			} `json:"materialDefinition"`
		} `json:"materialSpecifications"`
	} `json:"mix"`
}

type reference struct {
	ID string `json:"id"`
}

type orderData struct {
	ID           string `json:"id"`
	Quantity     int    `json:"quantity"`
	WorkRequests []struct {
		ID        string    `json:"id"`
		Quantity  int       `json:"quantity"`
		JobOrders []jobData `json:"jobOrders"`
	} `json:"workRequests"`
}

type jobData struct {
	ID             string    `json:"id"`
	DispatchStatus string    `json:"dispatchStatus"`
	Problem        string    `json:"problem"`
	WorkMaster     reference `json:"workMaster"`
	Equipment      *struct {
		ID     string     `json:"id"`
		Parent *reference `json:"parent"`
	} `json:"equipment"`
	JobResponse *struct {
		StartTime *time.Time `json:"startTime"`
	} `json:"jobResponse"`
}

// ReadState reads the graph and reshapes it for the drawing. now is the time
// that running jobs are measured against.
func ReadState(ctx context.Context, q Querier, now time.Time) (State, error) {
	var data stateData
	vars := map[string]any{"lines": shownLines, "mix": mixWorkMaster}
	if err := q.Do(ctx, stateQuery, vars, &data); err != nil {
		return State{}, err
	}

	// Empty lists, not null, so the page needn't check.
	state := State{Lines: []Line{}, Behind: []string{}, Ingredients: []Ingredient{}, JobSeconds: jobSeconds}

	jobs := map[string]*Job{} // unfinished jobs, by the machine that has them
	waiting := data.Waiting
	switch {
	case len(data.Running) > 0:
		state.Order = data.Running[0].order(now, jobs)
	case len(waiting) > 0:
		state.Order = waiting[0].order(now, jobs)
		waiting = waiting[1:]
	case len(data.Finished) > 0:
		state.Order = data.Finished[0].order(now, jobs)
	}
	for _, o := range waiting {
		state.Behind = append(state.Behind, orderName(o.ID))
	}
	if len(data.Newest) > 0 && data.Newest[0].RequestState == "Held" {
		state.Held = orderName(data.Newest[0].ID)
	}

	for _, l := range data.Lines {
		line := Line{ID: l.ID, Label: l.Label, Machines: []Machine{}}
		for _, m := range l.Children {
			machine := Machine{ID: m.ID, Label: m.Label, Job: jobs[m.ID]}
			if m.EquipmentClass != nil {
				machine.Kind = m.EquipmentClass.ID
			}
			for _, p := range m.Properties {
				if p.ClassProperty.Label == "state" {
					machine.State = p.Value
				}
			}
			line.Machines = append(line.Machines, machine)
		}
		// A batch is mixed before it's baked, and "mixer" sorts before "oven".
		slices.SortFunc(line.Machines, func(a, b Machine) int {
			return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.ID, b.ID))
		})
		state.Lines = append(state.Lines, line)
	}

	if data.Mix != nil {
		for _, s := range data.Mix.MaterialSpecifications {
			in := Ingredient{ID: s.MaterialDefinition.ID, Label: s.MaterialDefinition.Label, Unit: s.UnitOfMeasure}
			for _, lot := range s.MaterialDefinition.Lots {
				in.Left += lot.Quantity
			}
			if s.Quantity > 0 {
				// The tiny extra makes up for adding decimals in binary.
				in.Orders = int(math.Floor(in.Left/(s.Quantity*orderLoaves) + 1e-9))
			}
			state.Ingredients = append(state.Ingredients, in)
		}
		slices.SortFunc(state.Ingredients, func(a, b Ingredient) int { return cmp.Compare(a.ID, b.ID) })
	}
	return state, nil
}

// order reshapes one order, and adds its unfinished jobs to jobs.
func (o orderData) order(now time.Time, jobs map[string]*Job) *Order {
	order := &Order{Name: orderName(o.ID), Loaves: o.Quantity, Batches: []Batch{}}
	for _, wr := range o.WorkRequests {
		batch := Batch{ID: wr.ID, Number: batchNumber(wr.ID)}
		var mix, bake string
		for _, j := range wr.JobOrders {
			switch j.WorkMaster.ID {
			case mixWorkMaster:
				mix = j.DispatchStatus
			case bakeWorkMaster:
				bake = j.DispatchStatus
			}
			if j.Equipment == nil {
				continue
			}
			// Both of a batch's jobs run on the same line.
			if j.Equipment.Parent != nil {
				batch.Line = j.Equipment.Parent.ID
			}
			if j.DispatchStatus == "Completed" {
				continue
			}
			job := &Job{ID: j.ID, Batch: batch.Number, Problem: j.Problem}
			if j.JobResponse != nil && j.JobResponse.StartTime != nil {
				seconds := max(0, now.Sub(*j.JobResponse.StartTime).Seconds())
				job.RunningFor = &seconds
			}
			jobs[j.Equipment.ID] = job
		}
		batch.Place = place(mix, bake)
		if batch.Place == "finished" {
			order.Finished += wr.Quantity
		}
		order.Batches = append(order.Batches, batch)
	}
	slices.SortFunc(order.Batches, func(a, b Batch) int {
		return cmp.Or(cmp.Compare(a.Number, b.Number), cmp.Compare(a.ID, b.ID))
	})
	return order
}

// place works out where a batch is from the status of its mix and bake jobs.
func place(mix, bake string) string {
	switch {
	case bake == "Completed":
		return "finished"
	case bake == "Running":
		return "baking"
	case mix == "Completed":
		return "dough"
	case mix == "Running":
		return "mixing"
	default:
		return "waiting"
	}
}

// batchNumber is the number at the end of a batch's ID, such as 3 for
// order-1-batch-03, or 0 if there isn't one.
func batchNumber(id string) int {
	n, _ := strconv.Atoi(id[strings.LastIndex(id, "-")+1:])
	return n
}

// buttonOrder is the ID of an order placed with the button, which ends in 4
// random letters and digits.
var buttonOrder = regexp.MustCompile(`^order-\d{8}-\d{6}\.\d{3}-([a-z0-9]{4})$`)

// orderName is a name short enough to say out loud: K3F9 for
// order-20261220-142501.042-k3f9. An order from elsewhere keeps its whole ID.
func orderName(id string) string {
	if m := buttonOrder.FindStringSubmatch(id); m != nil {
		return strings.ToUpper(m[1])
	}
	return id
}

// Trace is what GET /api/factory-view/batches/{id}/trace returns: how one
// batch was made. Mix and Bake are nil until that job has started.
type Trace struct {
	Order string `json:"order"`
	Batch int    `json:"batch"`
	Mix   *Step  `json:"mix"`
	Bake  *Step  `json:"bake"`
}

// Step is one job: where and when it ran, and the lots it used and made. It
// has no lots until it's finished.
type Step struct {
	Machine  string     `json:"machine"`
	Started  *time.Time `json:"started"`
	Finished *time.Time `json:"finished"`
	Used     []Lot      `json:"used"`
	Made     []Lot      `json:"made"`
}

// Lot is how much of a lot a job used or made.
type Lot struct {
	ID       string  `json:"id"`
	Material string  `json:"material"`
	Quantity float64 `json:"quantity"`
	Unit     string  `json:"unit"`
}

// ReadTrace reads how a batch was made. It returns nil if there's no such batch.
func ReadTrace(ctx context.Context, q Querier, batch string) (*Trace, error) {
	var data struct {
		Batch *struct {
			ID                string    `json:"id"`
			OperationsRequest reference `json:"operationsRequest"`
			JobOrders         []struct {
				WorkMaster  reference `json:"workMaster"`
				JobResponse *struct {
					StartTime *time.Time `json:"startTime"`
					EndTime   *time.Time `json:"endTime"`
					Equipment struct {
						Label string `json:"label"`
					} `json:"equipment"`
					MaterialActuals []struct {
						MaterialUse   string  `json:"materialUse"`
						Quantity      float64 `json:"quantity"`
						UnitOfMeasure string  `json:"unitOfMeasure"`
						MaterialLot   struct {
							ID                 string `json:"id"`
							MaterialDefinition struct {
								Label string `json:"label"`
							} `json:"materialDefinition"`
						} `json:"materialLot"`
					} `json:"materialActuals"`
				} `json:"jobResponse"`
			} `json:"jobOrders"`
		} `json:"batch"`
	}
	if err := q.Do(ctx, traceQuery, map[string]any{"batch": batch}, &data); err != nil {
		return nil, err
	}
	if data.Batch == nil {
		return nil, nil
	}

	trace := &Trace{Order: orderName(data.Batch.OperationsRequest.ID), Batch: batchNumber(data.Batch.ID)}
	for _, j := range data.Batch.JobOrders {
		r := j.JobResponse
		if r == nil {
			continue
		}
		step := &Step{Machine: r.Equipment.Label, Started: r.StartTime, Finished: r.EndTime, Used: []Lot{}, Made: []Lot{}}
		for _, a := range r.MaterialActuals {
			lot := Lot{a.MaterialLot.ID, a.MaterialLot.MaterialDefinition.Label, a.Quantity, a.UnitOfMeasure}
			if a.MaterialUse == "Produced" {
				step.Made = append(step.Made, lot)
			} else {
				step.Used = append(step.Used, lot)
			}
		}
		for _, lots := range [][]Lot{step.Used, step.Made} {
			slices.SortFunc(lots, func(a, b Lot) int { return cmp.Compare(a.ID, b.ID) })
		}
		switch j.WorkMaster.ID {
		case mixWorkMaster:
			trace.Mix = step
		case bakeWorkMaster:
			trace.Bake = step
		}
	}
	return trace, nil
}

// StateHandler serves GET /api/factory-view/state.
func StateHandler(q Querier) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		state, err := ReadState(r.Context(), q, time.Now())
		if err != nil {
			fail(w, "read factory view", err)
			return
		}
		writeJSON(w, state)
	})
}

// batchID is what a batch's ID can look like. The one in the address comes
// from the public.
var batchID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

// TraceHandler serves GET /api/factory-view/batches/{id}/trace.
func TraceHandler(q Querier) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !batchID.MatchString(id) {
			http.Error(w, "not a batch ID", http.StatusBadRequest)
			return
		}
		trace, err := ReadTrace(r.Context(), q, id)
		if err != nil {
			fail(w, "trace batch", err)
			return
		}
		if trace == nil {
			http.Error(w, "no such batch", http.StatusNotFound)
			return
		}
		writeJSON(w, trace)
	})
}

// fail answers a request the graph couldn't. The detail goes to the log, not
// to the public page.
func fail(w http.ResponseWriter, what string, err error) {
	slog.Error(what, "err", err)
	http.Error(w, "couldn't read the graph", http.StatusBadGateway)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(v)
}
