package workflows

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/mattjustfyi/factory/internal/isa95"
)

// floorGraph holds one order's batch 1, the stock, and what the job handlers
// write, applying each mutation as Dgraph would.
type floorGraph struct {
	jobs      map[string]string // job ID to dispatch status
	order     string            // request state
	lots      map[string]Lot
	responses map[string]map[string]any // by ID, the fields set so far
	writes    int
	err       error
}

const (
	mixJob  = "a-batch-01-mix"
	bakeJob = "a-batch-01-bake"
)

func newFloorGraph() *floorGraph {
	lot := func(id, material string, quantity float64) Lot {
		return Lot{ID: id, Material: material, Quantity: quantity, UnitOfMeasure: "kg"}
	}
	return &floorGraph{
		jobs:  map[string]string{mixJob: "Waiting", bakeJob: "Waiting"},
		order: "Waiting",
		lots: map[string]Lot{
			"flour-lot-0001": lot("flour-lot-0001", "flour", 500),
			"water-lot-0001": lot("water-lot-0001", "water", 350),
			"yeast-lot-0001": lot("yeast-lot-0001", "yeast", 10),
		},
		responses: map[string]map[string]any{},
	}
}

func (f *floorGraph) Do(_ context.Context, query string, vars map[string]any, out any) error {
	if f.err != nil {
		return f.err
	}
	switch query {
	case jobQuery:
		return f.read(vars, out)
	case runningMutation:
		if job := vars["jobOrder"].(string); f.jobs[job] == "Waiting" {
			f.jobs[job] = "Running"
		}
	case completedMutation:
		f.jobs[vars["jobOrder"].(string)] = "Completed"
	case lotsMutation:
		for _, in := range vars["lots"].([]map[string]any) {
			id := in["id"].(string)
			f.lots[id] = Lot{ID: id, Material: in["materialDefinition"].(map[string]any)["id"].(string),
				Quantity: in["quantity"].(float64), UnitOfMeasure: in["unitOfMeasure"].(string)}
			if (in["status"] == "Consumed") != (in["quantity"].(float64) == 0) {
				return fmt.Errorf("lot %s: status %s with %v left", id, in["status"], in["quantity"])
			}
		}
	case responseMutation:
		in := vars["response"].(map[string]any)
		id := in["id"].(string)
		if f.responses[id] == nil {
			f.responses[id] = map[string]any{}
		}
		for field, value := range in {
			f.responses[id][field] = value
		}
	default:
		return fmt.Errorf("unexpected query: %s", query)
	}
	if query != responseMutation && query != lotsMutation && f.order == "Waiting" {
		f.order = "Running"
	}
	f.writes++
	return nil
}

func (f *floorGraph) read(vars map[string]any, out any) error {
	ref := func(id string) map[string]any { return map[string]any{"id": id} }
	machine := func(id, class string) map[string]any {
		return map[string]any{"id": id, "equipmentClass": ref(class)}
	}
	equipment, job := vars["equipment"].(string), vars["jobOrder"].(string)
	class := map[string]string{"mixer-1": "mixer", "oven-1": "oven"}[equipment]
	data := map[string]any{
		"machine": map[string]any{"equipmentClass": ref(class), "parent": map[string]any{
			"children": []any{machine("mixer-1", "mixer"), machine("oven-1", "oven")}}},
		"bake": map[string]any{"equipmentClass": ref("oven")},
	}
	if status, ok := f.jobs[job]; ok {
		spec := func(use, material string, quantity float64) map[string]any {
			var lots []Lot
			for _, lot := range f.lots {
				if lot.Material == material && lot.Quantity > 0 {
					lots = append(lots, lot)
				}
			}
			unit := "kg"
			if material == "bread" {
				unit = "loaf"
			}
			return map[string]any{"materialUse": use, "quantity": quantity, "unitOfMeasure": unit,
				"materialDefinition": map[string]any{"id": material, "lots": lots}}
		}
		class, specs := "mixer", []any{
			spec("Consumed", "flour", 0.5), spec("Consumed", "water", 0.35),
			spec("Consumed", "yeast", 0.01), spec("Produced", "dough", 0.86),
		}
		if job == bakeJob {
			class, specs = "oven", []any{spec("Consumed", "dough", 0.86), spec("Produced", "bread", 1)}
		}
		data["job"] = map[string]any{
			"dispatchStatus": status, "quantity": 100,
			"workRequest": map[string]any{"id": "a-batch-01", "operationsRequest": ref("a")},
			"workMaster":  map[string]any{"equipmentClass": ref(class), "materialSpecifications": specs},
		}
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}

var began = time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)

func report(equipment, job string, after time.Duration) isa95.Event {
	return isa95.Event{Equipment: equipment, JobOrder: job, Time: began.Add(after)}
}

// finishJob runs the steps the hub records for a done job, in order.
func finishJob(t *testing.T, s *Service, e isa95.Event) Finished {
	t.Helper()
	ctx := context.Background()
	done, err := s.ReadFinished(ctx, e)
	if err != nil {
		t.Fatal(err)
	}
	if done.Skip != "" {
		return done
	}
	if err := errors.Join(s.WriteLots(ctx, done), s.WriteResponse(ctx, e, done), s.MarkCompleted(ctx, e, done)); err != nil {
		t.Fatal(err)
	}
	return done
}

func (f *floorGraph) left() map[string]float64 {
	left := map[string]float64{}
	for id, lot := range f.lots {
		left[id] = lot.Quantity
	}
	return left
}

var afterMix = map[string]float64{
	"flour-lot-0001": 450, "water-lot-0001": 315, "yeast-lot-0001": 9, "a-batch-01-dough": 86,
}

func TestNormalJobs(t *testing.T) {
	g := newFloorGraph()
	s := New(g)

	if skip, err := s.Running(context.Background(), report("mixer-1", mixJob, 0)); skip != "" || err != nil {
		t.Fatal(skip, err)
	}
	if g.jobs[mixJob] != "Running" || g.order != "Running" {
		t.Errorf("after running: job %s, order %s", g.jobs[mixJob], g.order)
	}
	done := finishJob(t, s, report("mixer-1", mixJob, 5*time.Second))
	if done.Oven != "oven-1" || g.jobs[mixJob] != "Completed" || !reflect.DeepEqual(g.left(), afterMix) {
		t.Errorf("after mix: %+v, job %s, lots %v", done, g.jobs[mixJob], g.left())
	}
	response := g.responses[mixJob+"-response"]
	if response["startTime"] != "2026-12-27T10:00:00Z" || response["endTime"] != "2026-12-27T10:00:05Z" {
		t.Errorf("response times = %v", response)
	}
	if n := len(response["materialActuals"].([]map[string]any)); n != 4 {
		t.Errorf("%d actuals, want flour, water, yeast and dough", n)
	}

	finishJob(t, s, report("oven-1", bakeJob, 10*time.Second))
	if g.lots["a-batch-01-dough"].Quantity != 0 || g.lots["a-batch-01-bread"].Quantity != 100 {
		t.Errorf("after bake: lots %v", g.left())
	}
}

func TestSameDoneTwice(t *testing.T) {
	g := newFloorGraph()
	s := New(g)
	finishJob(t, s, report("mixer-1", mixJob, 0))
	writes := g.writes
	done := finishJob(t, s, report("mixer-1", mixJob, 0))
	// The oven is still named, so it's asked for its next job again.
	if done.Skip != skipRecorded || done.Oven != "oven-1" || g.writes != writes || !reflect.DeepEqual(g.left(), afterMix) {
		t.Errorf("second done: %+v, %d more writes, lots %v", done, g.writes-writes, g.left())
	}
}

// A step tried again has the amounts from the recorded read, so it writes the
// same thing.
func TestWritesTriedAgain(t *testing.T) {
	g := newFloorGraph()
	s := New(g)
	ctx := context.Background()
	done, err := s.ReadFinished(ctx, report("mixer-1", mixJob, 0))
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(s.WriteLots(ctx, done), s.WriteLots(ctx, done)); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(g.left(), afterMix) {
		t.Errorf("lots = %v", g.left())
	}
}

func TestDoneWithoutRunning(t *testing.T) {
	g := newFloorGraph()
	finishJob(t, New(g), report("mixer-1", mixJob, 0))
	response := g.responses[mixJob+"-response"]
	if _, ok := response["startTime"]; ok || g.jobs[mixJob] != "Completed" || g.order != "Running" {
		t.Errorf("response %v, job %s, order %s", response, g.jobs[mixJob], g.order)
	}
}

func TestRunningAfterDone(t *testing.T) {
	g := newFloorGraph()
	s := New(g)
	finishJob(t, s, report("mixer-1", mixJob, 5*time.Second))
	if _, err := s.Running(context.Background(), report("mixer-1", mixJob, 0)); err != nil {
		t.Fatal(err)
	}
	response := g.responses[mixJob+"-response"]
	if g.jobs[mixJob] != "Completed" || response["endTime"] == nil || response["materialActuals"] == nil {
		t.Errorf("job %s, response %v", g.jobs[mixJob], response)
	}
}

func TestNothingToRecord(t *testing.T) {
	for _, tt := range []struct{ name, equipment, job, skip string }{
		{"job typed by hand", "mixer-1", "by-hand", skipUnknown},
		{"no job", "mixer-1", "", skipUnknown},
		{"mix job on the oven", "oven-1", mixJob, skipMismatch},
		{"unknown machine", "mixer-9", mixJob, skipMismatch},
	} {
		t.Run(tt.name, func(t *testing.T) {
			g := newFloorGraph()
			s := New(g)
			skip, err := s.Running(context.Background(), report(tt.equipment, tt.job, 0))
			done := finishJob(t, s, report(tt.equipment, tt.job, 0))
			if err != nil || skip != tt.skip || done.Skip != tt.skip || g.writes != 0 {
				t.Errorf("skip = %q and %q, %v, %d writes", skip, done.Skip, err, g.writes)
			}
		})
	}
}

func TestStockRunsOutPartway(t *testing.T) {
	g := newFloorGraph()
	// Two part lots cover some of the 50 kg of flour, the lower ID first.
	g.lots["flour-lot-0001"] = Lot{ID: "flour-lot-0001", Material: "flour", Quantity: 20, UnitOfMeasure: "kg"}
	g.lots["flour-lot-0002"] = Lot{ID: "flour-lot-0002", Material: "flour", Quantity: 10, UnitOfMeasure: "kg"}
	done := finishJob(t, New(g), report("mixer-1", mixJob, 0))
	if want := []Shortage{{"flour", 50, 30}}; !reflect.DeepEqual(done.Shortages, want) {
		t.Errorf("shortages = %v, want %v", done.Shortages, want)
	}
	if g.lots["flour-lot-0001"].Quantity != 0 || g.lots["flour-lot-0002"].Quantity != 0 ||
		g.lots["a-batch-01-dough"].Quantity != 86 || g.jobs[mixJob] != "Completed" {
		t.Errorf("lots %v, job %s", g.left(), g.jobs[mixJob])
	}
	if first := done.Actuals[0]; first != (Actual{"flour-lot-0001", "Consumed", 20, "kg"}) {
		t.Errorf("first actual = %+v", first)
	}
}

// Dough mixed ahead stays with its batch, so a loaf traces back to the right
// flour.
func TestBakeUsesItsOwnDough(t *testing.T) {
	g := newFloorGraph()
	for _, id := range []string{"a-batch-00-dough", "a-batch-01-dough"} {
		g.lots[id] = Lot{ID: id, Material: "dough", Quantity: 86, UnitOfMeasure: "kg"}
	}
	finishJob(t, New(g), report("oven-1", bakeJob, 0))
	if g.lots["a-batch-01-dough"].Quantity != 0 || g.lots["a-batch-00-dough"].Quantity != 86 {
		t.Errorf("lots = %v", g.left())
	}
}

func TestJobGraphDown(t *testing.T) {
	g := newFloorGraph()
	g.err = errors.New("connection refused")
	s := New(g)
	ctx, e := context.Background(), report("mixer-1", mixJob, 0)
	_, readErr := s.ReadFinished(ctx, e)
	_, runningErr := s.Running(ctx, e)
	done := Finished{Lots: []Lot{{ID: "l"}}}
	for _, err := range []error{readErr, runningErr, s.WriteLots(ctx, done), s.WriteResponse(ctx, e, done), s.MarkCompleted(ctx, e, done)} {
		if !errors.Is(err, g.err) {
			t.Errorf("err = %v", err)
		}
	}
}
