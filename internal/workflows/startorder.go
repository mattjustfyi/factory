// Package workflows holds the data hub's order workflows. For now that is
// start order: it checks there's enough stock for an order, splits it into
// batches and jobs, and claims the first mix job for Line 1's mixer. The caller
// sends the job. Nothing in it knows about Restate, which calls it.
//
// Each step is a separate call, so the caller can record each one: a write
// that is tried again still has the answer the stock check gave.
package workflows

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mattjustfyi/factory/internal/graph"
)

//go:embed read.graphql
var readQuery string

//go:embed write.graphql
var writeMutation string

//go:embed claim.graphql
var claimMutation string

//go:embed clear.graphql
var clearMutation string

// An order is split into batches of 100 loaves, with any remainder in the
// last one.
const (
	batchLoaves = 100
	maxLoaves   = 10_000
)

// The work masters each batch's two job orders point at. What an order needs
// comes from their material specifications in the graph.
const (
	mixWorkMaster  = "mix-dough"
	bakeWorkMaster = "bake-bread"
)

// The production line every order runs on, until there's a choice of two.
const line = "line-1"

// idTaken is what Dgraph's error says when a mutation adds an ID that's already
// there. It's Dgraph's own wording, so check it when upgrading Dgraph: if it
// changed, a write that had already got through would be retried as a failure.
const idTaken = "already exists"

// ErrBadOrder marks an order that can never be started, however often it is
// tried. Any other error may pass, such as the graph being down.
var ErrBadOrder = errors.New("bad order")

// Querier runs a GraphQL query or mutation. *graph.Client is one.
type Querier interface {
	Do(ctx context.Context, query string, vars map[string]any, out any) error
}

var _ Querier = (*graph.Client)(nil)

// Order is what start order found out about one order before writing it.
type Order struct {
	ID       string `json:"id"`
	Quantity int    `json:"quantity"`
	// ReceivedAt is when the data hub got the order. The caller sets it.
	ReceivedAt time.Time `json:"receivedAt,omitzero"`
	// Exists is true if the graph already has the order, so there's nothing
	// left to do.
	Exists bool `json:"exists,omitempty"`
	// Shortages are the materials there isn't enough of. An order with any is
	// held, not split.
	Shortages []Shortage `json:"shortages,omitempty"`
	// Mixer is the machine the order's mix jobs run on.
	Mixer string `json:"mixer,omitempty"`
}

// FirstMixJob is the ID of the first batch's mix job.
func (o Order) FirstMixJob() string { return batchID(o.ID, 1) + mixSuffix }

// Held reports whether the order is waiting for materials.
func (o Order) Held() bool { return len(o.Shortages) > 0 }

// Shortage is one material an order needs more of than is in stock.
type Shortage struct {
	Material string  `json:"material"`
	Need     float64 `json:"need"`
	Have     float64 `json:"have"`
}

// Service starts orders in the graph.
type Service struct {
	graph Querier
}

// New returns a Service that writes to g.
func New(g Querier) *Service { return &Service{graph: g} }

// The shape of the read query's data, as Dgraph returns it.
type readData struct {
	Order *struct {
		ID string `json:"id"`
	} `json:"order"`
	Mix  *workMaster `json:"mix"`
	Bake *workMaster `json:"bake"`
	Line *struct {
		Children []struct {
			ID             string     `json:"id"`
			EquipmentClass *reference `json:"equipmentClass"`
		} `json:"children"`
	} `json:"line"`
	Lots []struct {
		Quantity           float64   `json:"quantity"`
		MaterialDefinition reference `json:"materialDefinition"`
	} `json:"lots"`
}

type workMaster struct {
	EquipmentClass         reference `json:"equipmentClass"`
	MaterialSpecifications []struct {
		MaterialUse        string    `json:"materialUse"`
		Quantity           float64   `json:"quantity"`
		MaterialDefinition reference `json:"materialDefinition"`
	} `json:"materialSpecifications"`
}

type reference struct {
	ID string `json:"id"`
}

// Read looks up the order and its mixer and checks there's enough stock for it,
// writing nothing. A quantity outside 1 to 10,000 is an ErrBadOrder.
//
// Stock is what's in the available lots now: it doesn't allow for what other
// unfinished orders will use.
func (s *Service) Read(ctx context.Context, id string, quantity int) (Order, error) {
	if quantity < 1 || quantity > maxLoaves {
		return Order{}, fmt.Errorf("%w: quantity %d isn't between 1 and %d", ErrBadOrder, quantity, maxLoaves)
	}

	var data readData
	vars := map[string]any{"order": id, "mix": mixWorkMaster, "bake": bakeWorkMaster, "line": line}
	if err := s.graph.Do(ctx, readQuery, vars, &data); err != nil {
		return Order{}, fmt.Errorf("start order: read %s: %w", id, err)
	}
	order := Order{ID: id, Quantity: quantity}
	if data.Order != nil {
		order.Exists = true
		return order, nil
	}
	// Without the recipe an order would seem to need nothing. Not an
	// ErrBadOrder: the graph may just not be loaded yet.
	if data.Mix == nil || data.Bake == nil {
		return Order{}, fmt.Errorf("start order: read %s: the recipe isn't in the graph", id)
	}

	// The mixer is the machine on the line of the type the mix step runs on.
	if data.Line != nil {
		for _, m := range data.Line.Children {
			if m.EquipmentClass != nil && m.EquipmentClass.ID == data.Mix.EquipmentClass.ID {
				order.Mixer = m.ID
			}
		}
	}
	if order.Mixer == "" {
		return Order{}, fmt.Errorf("start order: read %s: %s has no machine for %s", id, line, mixWorkMaster)
	}

	// An order needs everything its steps consume, except what one of them
	// makes for another.
	need, made := map[string]float64{}, map[string]bool{}
	for _, wm := range []*workMaster{data.Mix, data.Bake} {
		for _, spec := range wm.MaterialSpecifications {
			switch spec.MaterialUse {
			case "Consumed":
				need[spec.MaterialDefinition.ID] += spec.Quantity * float64(quantity)
			case "Produced":
				made[spec.MaterialDefinition.ID] = true
			}
		}
	}
	have := map[string]float64{}
	for _, lot := range data.Lots {
		have[lot.MaterialDefinition.ID] += lot.Quantity
	}
	for _, material := range slices.Sorted(maps.Keys(need)) {
		if !made[material] && have[material] < need[material] {
			order.Shortages = append(order.Shortages, Shortage{material, need[material], have[material]})
		}
	}
	return order, nil
}

// Write adds the order to the graph, with its batches and their jobs, or as
// held with none. One mutation is one transaction in Dgraph, so an order is
// never half written.
//
// Writing an order that's already there does nothing: an earlier try got
// through, and its answer was lost.
func (s *Service) Write(ctx context.Context, o Order) error {
	if o.Exists {
		return nil
	}
	err := s.graph.Do(ctx, writeMutation, map[string]any{"order": orderInput(o)}, nil)
	var gqlErrs graph.Errors
	if errors.As(err, &gqlErrs) && strings.Contains(err.Error(), idTaken) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("start order: write %s: %w", o.ID, err)
	}
	return nil
}

// Claim sets the first mix job's machine to the mixer, before the job is sent,
// so a job that's been sent but not yet reported as running isn't sent again.
func (s *Service) Claim(ctx context.Context, o Order) error {
	return s.setClaim(ctx, claimMutation, o)
}

// Clear undoes Claim, for a job the mixer didn't take.
func (s *Service) Clear(ctx context.Context, o Order) error {
	return s.setClaim(ctx, clearMutation, o)
}

func (s *Service) setClaim(ctx context.Context, mutation string, o Order) error {
	job := o.FirstMixJob()
	var out struct {
		UpdateJobOrder struct {
			NumUids int `json:"numUids"`
		} `json:"updateJobOrder"`
	}
	vars := map[string]any{"jobOrder": job, "equipment": o.Mixer}
	if err := s.graph.Do(ctx, mutation, vars, &out); err != nil {
		return fmt.Errorf("start order: claim on %s: %w", job, err)
	}
	// Dgraph doesn't call an update that matched nothing an error.
	if out.UpdateJobOrder.NumUids == 0 {
		return fmt.Errorf("start order: claim on %s: the job isn't in the graph", job)
	}
	return nil
}

// orderInput is the nested input for one order: the operations request and,
// unless it's held, its work requests (batches) and each batch's mix and bake
// job orders, all waiting.
func orderInput(o Order) map[string]any {
	input := map[string]any{
		"id":           o.ID,
		"label":        label(o.Quantity),
		"quantity":     o.Quantity,
		"requestState": "Held",
	}
	if !o.ReceivedAt.IsZero() {
		input["receivedAt"] = o.ReceivedAt.UTC().Format(time.RFC3339Nano)
	}
	if o.Held() {
		return input
	}

	var workRequests []map[string]any
	for left, n := o.Quantity, 1; left > 0; left, n = left-batchLoaves, n+1 {
		batchID := batchID(o.ID, n)
		loaves := min(left, batchLoaves)
		workRequests = append(workRequests, map[string]any{
			"id":       batchID,
			"label":    fmt.Sprintf("Batch %d", n),
			"quantity": loaves,
			"jobOrders": []map[string]any{
				jobOrder(batchID+mixSuffix, mixWorkMaster, loaves),
				jobOrder(batchID+"-bake", bakeWorkMaster, loaves),
			},
		})
	}
	input["requestState"] = "Waiting"
	input["workRequests"] = workRequests
	return input
}

const mixSuffix = "-mix"

func batchID(order string, n int) string { return fmt.Sprintf("%s-batch-%02d", order, n) }

func jobOrder(id, workMaster string, loaves int) map[string]any {
	return map[string]any{
		"id":             id,
		"workMaster":     map[string]any{"id": workMaster},
		"quantity":       loaves,
		"dispatchStatus": "Waiting",
	}
}

// label is an order's name on the page, such as "1,000 loaves".
func label(loaves int) string {
	if loaves == 1 {
		return "1 loaf"
	}
	s := strconv.Itoa(loaves)
	if len(s) > 3 {
		s = s[:len(s)-3] + "," + s[len(s)-3:]
	}
	return s + " loaves"
}
