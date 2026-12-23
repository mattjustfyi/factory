package workflows

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"regexp"
	"testing"
	"time"

	"github.com/mattjustfyi/factory/internal/graph"
)

// fakeGraph holds the recipe and one lot of each ingredient, with the amounts
// in stock. orders are the ones written; orderExists makes the read find the
// order, and readErr and writeErr fail the two requests.
type fakeGraph struct {
	stock       map[string]float64
	orderExists bool
	readErr     error
	writeErr    error
	noMixer     bool
	noJob       bool
	reads       int
	// claims is each job's machine.
	claims map[string]string
	orders []map[string]any
}

func newFakeGraph() *fakeGraph {
	return &fakeGraph{
		stock:  map[string]float64{"flour": 500000, "water": 350000, "yeast": 10000},
		claims: map[string]string{},
	}
}

func (f *fakeGraph) Do(_ context.Context, query string, vars map[string]any, out any) error {
	if query == writeMutation {
		if f.writeErr != nil {
			return f.writeErr
		}
		f.orders = append(f.orders, vars["order"].(map[string]any))
		return nil
	}

	if query == claimMutation || query == clearMutation {
		if f.writeErr != nil {
			return f.writeErr
		}
		if f.noJob {
			return json.Unmarshal([]byte(`{"updateJobOrder":{"numUids":0}}`), out)
		}
		job := vars["jobOrder"].(string)
		if query == claimMutation {
			f.claims[job] = vars["equipment"].(string)
		} else if f.claims[job] == vars["equipment"] {
			delete(f.claims, job)
		}
		return json.Unmarshal([]byte(`{"updateJobOrder":{"numUids":1}}`), out)
	}

	f.reads++
	if f.readErr != nil {
		return f.readErr
	}
	spec := func(use, material string, quantity float64) map[string]any {
		return map[string]any{"materialUse": use, "quantity": quantity,
			"materialDefinition": map[string]any{"id": material}}
	}
	class := func(id string) map[string]any { return map[string]any{"id": id} }
	machine := func(id, c string) map[string]any {
		return map[string]any{"id": id, "equipmentClass": class(c)}
	}
	machines := []any{machine("oven-1", "oven"), machine("mixer-1", "mixer")}
	if f.noMixer {
		machines = machines[:1]
	}
	data := map[string]any{
		"line": map[string]any{"children": machines},
		"mix": map[string]any{"equipmentClass": class("mixer"), "materialSpecifications": []any{
			spec("Consumed", "flour", 0.5), spec("Consumed", "water", 0.35),
			spec("Consumed", "yeast", 0.01), spec("Produced", "dough", 0.86),
		}},
		"bake": map[string]any{"equipmentClass": class("oven"), "materialSpecifications": []any{
			spec("Consumed", "dough", 0.86), spec("Produced", "bread", 1),
		}},
	}
	if f.orderExists {
		data["order"] = map[string]any{"id": vars["order"]}
	}
	var lots []any
	for material, quantity := range f.stock {
		lots = append(lots, map[string]any{"quantity": quantity,
			"materialDefinition": map[string]any{"id": material}})
	}
	data["lots"] = lots
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}

func start(g *fakeGraph, quantity int) (Order, error) {
	s := New(g)
	o, err := s.Read(context.Background(), "order-1", quantity)
	if err != nil {
		return o, err
	}
	return o, s.Write(context.Background(), o)
}

func batches(order map[string]any) []map[string]any {
	wrs, _ := order["workRequests"].([]map[string]any)
	return wrs
}

func TestStartOrder(t *testing.T) {
	g := newFakeGraph()
	o, err := start(g, 1000)
	if err != nil || o.Held() || len(g.orders) != 1 {
		t.Fatalf("start = %+v, %v, %d orders written", o, err, len(g.orders))
	}
	order := g.orders[0]
	if order["id"] != "order-1" || order["label"] != "1,000 loaves" ||
		order["quantity"] != 1000 || order["requestState"] != "Waiting" {
		t.Errorf("order = %v", order)
	}
	wrs := batches(order)
	if len(wrs) != 10 {
		t.Fatalf("%d batches, want 10", len(wrs))
	}
	b3 := wrs[2]
	if b3["id"] != "order-1-batch-03" || b3["label"] != "Batch 3" || b3["quantity"] != 100 {
		t.Errorf("batch 3 = %v", b3)
	}
	jobs := b3["jobOrders"].([]map[string]any)
	if len(jobs) != 2 {
		t.Fatalf("%d job orders, want 2", len(jobs))
	}
	for i, want := range []struct{ id, workMaster string }{
		{"order-1-batch-03-mix", "mix-dough"},
		{"order-1-batch-03-bake", "bake-bread"},
	} {
		j := jobs[i]
		if j["id"] != want.id || j["workMaster"].(map[string]any)["id"] != want.workMaster ||
			j["quantity"] != 100 || j["dispatchStatus"] != "Waiting" {
			t.Errorf("job %d = %v", i, j)
		}
	}
}

func TestRemainderBatch(t *testing.T) {
	g := newFakeGraph()
	if _, err := start(g, 250); err != nil {
		t.Fatal(err)
	}
	var got []int
	for _, wr := range batches(g.orders[0]) {
		loaves := wr["quantity"].(int)
		for _, j := range wr["jobOrders"].([]map[string]any) {
			if j["quantity"] != loaves {
				t.Errorf("job %v has quantity %v, its batch %d", j["id"], j["quantity"], loaves)
			}
		}
		got = append(got, loaves)
	}
	if want := []int{100, 100, 50}; !reflect.DeepEqual(got, want) {
		t.Errorf("batches = %v, want %v", got, want)
	}
}

func TestExistingOrder(t *testing.T) {
	g := newFakeGraph()
	g.orderExists = true
	o, err := start(g, 1000)
	if err != nil || !o.Exists || len(g.orders) != 0 {
		t.Errorf("start = %+v, %v, %d orders written, want none", o, err, len(g.orders))
	}
}

// 1,000 loaves take 500 kg of flour. Dough isn't in stock at all, and doesn't
// have to be: the mix step makes it.
func TestStock(t *testing.T) {
	for _, material := range []string{"flour", "water", "yeast"} {
		t.Run(material, func(t *testing.T) {
			g := newFakeGraph()
			g.stock[material] = 1
			o, err := start(g, 1000)
			if err != nil || len(o.Shortages) != 1 || o.Shortages[0].Material != material || o.Shortages[0].Have != 1 {
				t.Fatalf("start = %+v, %v, want short of %s", o, err, material)
			}
			order := g.orders[0]
			if order["requestState"] != "Held" || len(batches(order)) != 0 {
				t.Errorf("order = %v, want held with no batches", order)
			}
		})
	}

	// Just enough is enough.
	g := newFakeGraph()
	g.stock = map[string]float64{"flour": 500, "water": 350, "yeast": 10}
	if o, err := start(g, 1000); err != nil || o.Held() {
		t.Errorf("start = %+v, %v, want not held", o, err)
	}
}

func TestQuantity(t *testing.T) {
	for _, quantity := range []int{-1, 0, 10_001} {
		g := newFakeGraph()
		if _, err := start(g, quantity); !errors.Is(err, ErrBadOrder) || g.reads != 0 {
			t.Errorf("quantity %d: err = %v after %d reads, want ErrBadOrder before any", quantity, err, g.reads)
		}
	}
	for quantity, want := range map[int]int{1: 1, 10_000: 100} {
		g := newFakeGraph()
		if _, err := start(g, quantity); err != nil {
			t.Errorf("quantity %d: %v", quantity, err)
		} else if got := len(batches(g.orders[0])); got != want {
			t.Errorf("quantity %d: %d batches, want %d", quantity, got, want)
		}
	}
}

// Errors that may pass aren't ErrBadOrder, so they're tried again.
func TestGraphDown(t *testing.T) {
	down := errors.New("connection refused")
	for name, g := range map[string]*fakeGraph{
		"read":  {readErr: down},
		"write": {stock: newFakeGraph().stock, writeErr: down},
	} {
		if _, err := start(g, 1000); !errors.Is(err, down) || errors.Is(err, ErrBadOrder) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestOrderAlreadyWritten(t *testing.T) {
	g := newFakeGraph()
	g.writeErr = graph.Errors{{Message: "id order-1 already exists for field id inside type OperationsRequest"}}
	if _, err := start(g, 1000); err != nil {
		t.Errorf("err = %v, want none: an earlier try wrote it", err)
	}
}

func TestClaim(t *testing.T) {
	g := newFakeGraph()
	o, err := start(g, 1000)
	if err != nil || o.Mixer != "mixer-1" {
		t.Fatalf("start = %+v, %v, want mixer-1", o, err)
	}
	// The claimed job must be one the order was written with.
	written := batches(g.orders[0])[0]["jobOrders"].([]map[string]any)[0]["id"]
	if o.FirstMixJob() != written {
		t.Errorf("first mix job = %q, wrote %q", o.FirstMixJob(), written)
	}

	s := New(g)
	if err := s.Claim(context.Background(), o); err != nil || g.claims["order-1-batch-01-mix"] != "mixer-1" {
		t.Errorf("claim: %v, claims = %v", err, g.claims)
	}
	if err := s.Clear(context.Background(), o); err != nil || len(g.claims) != 0 {
		t.Errorf("clear: %v, claims = %v", err, g.claims)
	}

	g.noJob = true
	if err := s.Claim(context.Background(), o); err == nil {
		t.Error("claiming a job that isn't there: no error")
	}
}

func TestNoMixer(t *testing.T) {
	g := newFakeGraph()
	g.noMixer = true
	if _, err := start(g, 1000); err == nil || errors.Is(err, ErrBadOrder) || len(g.orders) != 0 {
		t.Errorf("err = %v, %d orders written, want a retryable error and none", err, len(g.orders))
	}
}

// The order's input must use the schema's field names and set every required
// field, so a typo or a new required field fails here rather than on the
// first order against Dgraph.
func TestOrderInputMatchesSchema(t *testing.T) {
	raw, err := os.ReadFile("../../graph/schema.graphql")
	if err != nil {
		t.Fatal(err)
	}
	// Each type's fields, with true for required (!) ones.
	types := map[string]map[string]bool{}
	for _, m := range regexp.MustCompile(`(?ms)^type (\w+) \{(.*?)^\}`).FindAllStringSubmatch(string(raw), -1) {
		fields := map[string]bool{}
		for _, f := range regexp.MustCompile(`(?m)^\s+(\w+): (\[?\w+\]?)(!?)`).FindAllStringSubmatch(m[2], -1) {
			fields[f[1]] = f[3] == "!"
		}
		types[m[1]] = fields
	}
	// Dgraph fills in the links back up (@hasInverse) when they're nested.
	filledByDgraph := map[string]bool{"WorkRequest.operationsRequest": true, "JobOrder.workRequest": true}

	check := func(typ string, in map[string]any) {
		fields, ok := types[typ]
		if !ok {
			t.Fatalf("type %s not in the schema", typ)
		}
		for key := range in {
			if _, ok := fields[key]; !ok {
				t.Errorf("%s has no field %q", typ, key)
			}
		}
		for field, required := range fields {
			if _, set := in[field]; required && !set && !filledByDgraph[typ+"."+field] {
				t.Errorf("%s.%s is required but not set", typ, field)
			}
		}
	}

	in := orderInput(Order{ID: "order-1", Quantity: 1000})
	check("OperationsRequest", in)
	check("WorkRequest", batches(in)[0])
	check("JobOrder", batches(in)[0]["jobOrders"].([]map[string]any)[0])

	held := orderInput(Order{ID: "order-1", Quantity: 1000, Shortages: []Shortage{{Material: "flour"}}})
	check("OperationsRequest", held)
	if !regexp.MustCompile(`(?ms)^enum RequestState \{[^}]*\bHeld\b`).Match(raw) {
		t.Errorf("RequestState has no %v", held["requestState"])
	}
}

// The page finds the newest order by when it was received, so an order carries
// that time, held or not.
func TestReceivedAt(t *testing.T) {
	at := time.Date(2026, 12, 23, 4, 20, 56, 363_000_000, time.UTC)
	for _, o := range []Order{
		{ID: "order-1", Quantity: 1000, ReceivedAt: at},
		{ID: "order-1", Quantity: 1000, ReceivedAt: at, Shortages: []Shortage{{Material: "flour"}}},
	} {
		if got := orderInput(o)["receivedAt"]; got != "2026-12-23T04:20:56.363Z" {
			t.Errorf("receivedAt = %v", got)
		}
	}
}
