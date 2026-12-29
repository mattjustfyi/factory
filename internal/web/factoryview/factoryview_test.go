package factoryview

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

// fakeGraph answers every query with the same data, or an error.
type fakeGraph struct {
	data string
	err  error
}

func (f fakeGraph) Do(_ context.Context, _ string, _ map[string]any, out any) error {
	if f.err != nil {
		return f.err
	}
	return json.Unmarshal([]byte(f.data), out)
}

var now = time.Date(2026, 12, 28, 9, 0, 12, 0, time.UTC)

func read(t *testing.T, data string) State {
	t.Helper()
	state, err := ReadState(context.Background(), fakeGraph{data: data}, now)
	if err != nil {
		t.Fatal(err)
	}
	return state
}

// An order partway through: one batch finished, one stuck in the oven, one
// sent to the mixer but not started, and one waiting.
const midOrder = `{
	"lines": [{"id": "line-1", "label": "Line 1", "children": [
		{"id": "oven-1", "label": "Oven 1", "equipmentClass": {"id": "oven"},
			"properties": [{"classProperty": {"label": "state"}, "value": "running"}]},
		{"id": "mixer-1", "label": "Mixer 1", "equipmentClass": {"id": "mixer"},
			"properties": [{"classProperty": {"label": "state"}, "value": "done"}]}]}],
	"running": [{"id": "order-20261228-085900.000-k3f9", "quantity": 400, "requestState": "Running", "workRequests": [
		{"id": "o-batch-10", "quantity": 100, "jobOrders": [
			{"id": "o-batch-10-mix", "dispatchStatus": "Waiting", "workMaster": {"id": "mix-dough"}},
			{"id": "o-batch-10-bake", "dispatchStatus": "Waiting", "workMaster": {"id": "bake-bread"}}]},
		{"id": "o-batch-03", "quantity": 100, "jobOrders": [
			{"id": "o-batch-03-mix", "dispatchStatus": "Waiting", "workMaster": {"id": "mix-dough"},
				"equipment": {"id": "mixer-1", "parent": {"id": "line-1"}}},
			{"id": "o-batch-03-bake", "dispatchStatus": "Waiting", "workMaster": {"id": "bake-bread"}}]},
		{"id": "o-batch-02", "quantity": 100, "jobOrders": [
			{"id": "o-batch-02-bake", "dispatchStatus": "Running", "problem": "Stuck", "workMaster": {"id": "bake-bread"},
				"equipment": {"id": "oven-1", "parent": {"id": "line-1"}}, "jobResponse": {"startTime": "2026-12-28T09:00:00Z"}},
			{"id": "o-batch-02-mix", "dispatchStatus": "Completed", "workMaster": {"id": "mix-dough"},
				"equipment": {"id": "mixer-1", "parent": {"id": "line-1"}}}]},
		{"id": "o-batch-01", "quantity": 100, "jobOrders": [
			{"id": "o-batch-01-mix", "dispatchStatus": "Completed", "workMaster": {"id": "mix-dough"},
				"equipment": {"id": "mixer-1", "parent": {"id": "line-1"}}},
			{"id": "o-batch-01-bake", "dispatchStatus": "Completed", "problem": "Late", "workMaster": {"id": "bake-bread"},
				"equipment": {"id": "oven-1", "parent": {"id": "line-1"}}}]}]}],
	"waiting": [{"id": "order-curl-1", "quantity": 1000}],
	"finished": [{"id": "order-old", "quantity": 1000}],
	"newest": [{"id": "order-curl-1", "requestState": "Waiting"}],
	"mix": {"materialSpecifications": [
		{"quantity": 0.01, "unitOfMeasure": "kg", "materialDefinition": {"id": "yeast", "label": "Yeast", "lots": [{"quantity": 19.99}]}},
		{"quantity": 0.35, "unitOfMeasure": "kg", "materialDefinition": {"id": "water", "label": "Water", "lots": []}},
		{"quantity": 0.5, "unitOfMeasure": "kg", "materialDefinition": {"id": "flour", "label": "Flour", "lots": [{"quantity": 1000}, {"quantity": 500}]}}]}
}`

func TestReadStateMidOrder(t *testing.T) {
	state := read(t, midOrder)

	if o := state.Order; o == nil || o.Name != "K3F9" || o.Loaves != 400 || o.Finished != 100 {
		t.Fatalf("order = %+v", o)
	}
	wantBatches := []Batch{
		{"o-batch-01", 1, "finished", "line-1"},
		{"o-batch-02", 2, "baking", "line-1"},
		{"o-batch-03", 3, "waiting", "line-1"},
		{"o-batch-10", 10, "waiting", ""},
	}
	if !reflect.DeepEqual(state.Order.Batches, wantBatches) {
		t.Errorf("batches = %+v, want %+v", state.Order.Batches, wantBatches)
	}
	if !reflect.DeepEqual(state.Queued, []QueuedOrder{{"order-curl-1", 1000}}) || state.Held != "" {
		t.Errorf("queued = %v, held = %q", state.Queued, state.Held)
	}

	if len(state.Lines) != 1 || len(state.Lines[0].Machines) != 2 {
		t.Fatalf("lines = %+v", state.Lines)
	}
	// The mixer comes first, whatever order the graph gives them in.
	mixer, oven := state.Lines[0].Machines[0], state.Lines[0].Machines[1]
	if mixer.Kind != "mixer" || mixer.Job == nil || mixer.Job.Batch != 3 || mixer.Job.RunningFor != nil {
		t.Errorf("mixer = %+v, job %+v; want batch 3, not started", mixer, mixer.Job)
	}
	if j := oven.Job; j == nil || j.ID != "o-batch-02-bake" || j.Problem != "Stuck" || j.RunningFor == nil || *j.RunningFor != 12 {
		t.Errorf("oven job = %+v, want batch 2 stuck after 12 seconds", j)
	}

	wantIngredients := []Ingredient{
		{"flour", "Flour", 1500, "kg", 3},
		{"water", "Water", 0, "kg", 0},
		{"yeast", "Yeast", 19.99, "kg", 1},
	}
	if !reflect.DeepEqual(state.Ingredients, wantIngredients) {
		t.Errorf("ingredients = %+v, want %+v", state.Ingredients, wantIngredients)
	}
}

// With nothing running, the oldest waiting order is shown, and isn't also
// queued behind itself.
func TestReadStateWaiting(t *testing.T) {
	state := read(t, `{"waiting": [{"id": "a"}, {"id": "b"}], "finished": [{"id": "c"}]}`)
	if state.Order.Name != "a" || !reflect.DeepEqual(state.Queued, []QueuedOrder{{Name: "b"}}) {
		t.Errorf("order = %+v, queued = %v; want a, then b", state.Order, state.Queued)
	}
}

func TestReadStateFinishedAndHeld(t *testing.T) {
	state := read(t, `{"finished": [{"id": "c"}], "newest": [{"id": "d", "requestState": "Held"}]}`)
	if state.Order.Name != "c" || state.Held != "d" {
		t.Errorf("order = %+v, held = %q; want c, with d held", state.Order, state.Held)
	}
}

// An empty graph reads as empty lists, never null.
func TestReadStateEmpty(t *testing.T) {
	got, _ := json.Marshal(read(t, `{}`))
	want := `{"lines":[],"order":null,"queued":[],"ingredients":[],"jobSeconds":5}`
	if string(got) != want {
		t.Errorf("JSON = %s, want %s", got, want)
	}
}

func TestPlace(t *testing.T) {
	tests := []struct{ mix, bake, want string }{
		{"Waiting", "Waiting", "waiting"},
		{"Running", "Waiting", "mixing"},
		{"Completed", "Waiting", "dough"},
		{"Completed", "Running", "baking"},
		{"Completed", "Completed", "finished"},
		{"", "", "waiting"},
	}
	for _, tt := range tests {
		if got := place(tt.mix, tt.bake); got != tt.want {
			t.Errorf("place(%q, %q) = %q, want %q", tt.mix, tt.bake, got, tt.want)
		}
	}
}

// A batch that's in the oven: its dough can be traced, its bread not yet.
func TestReadTrace(t *testing.T) {
	trace, err := ReadTrace(context.Background(), fakeGraph{data: `{"batch": {
		"id": "o-batch-02", "operationsRequest": {"id": "order-20261228-085900.000-k3f9"}, "jobOrders": [
			{"workMaster": {"id": "bake-bread"}, "jobResponse": {
				"startTime": "2026-12-28T09:00:06Z", "equipment": {"label": "Oven 1"}}},
			{"workMaster": {"id": "mix-dough"}, "jobResponse": {
				"startTime": "2026-12-28T09:00:00Z", "endTime": "2026-12-28T09:00:05Z", "equipment": {"label": "Mixer 1"},
				"materialActuals": [
					{"materialUse": "Produced", "quantity": 86, "unitOfMeasure": "kg",
						"materialLot": {"id": "o-batch-02-dough", "materialDefinition": {"label": "Dough"}}},
					{"materialUse": "Consumed", "quantity": 1, "unitOfMeasure": "kg",
						"materialLot": {"id": "yeast-lot-0001", "materialDefinition": {"label": "Yeast"}}},
					{"materialUse": "Consumed", "quantity": 50, "unitOfMeasure": "kg",
						"materialLot": {"id": "flour-lot-0001", "materialDefinition": {"label": "Flour"}}}]}}]}}`}, "o-batch-02")
	if err != nil {
		t.Fatal(err)
	}
	if trace.Order != "K3F9" || trace.Batch != 2 {
		t.Errorf("trace = %+v, want order K3F9, batch 2", trace)
	}
	if m := trace.Mix; m == nil || m.Machine != "Mixer 1" || m.Started == nil || m.Finished == nil ||
		!reflect.DeepEqual(m.Used, []Lot{{"flour-lot-0001", "Flour", 50, "kg"}, {"yeast-lot-0001", "Yeast", 1, "kg"}}) ||
		!reflect.DeepEqual(m.Made, []Lot{{"o-batch-02-dough", "Dough", 86, "kg"}}) {
		t.Errorf("mix = %+v", m)
	}
	if b := trace.Bake; b == nil || b.Started == nil || b.Finished != nil || len(b.Used) != 0 || len(b.Made) != 0 {
		t.Errorf("bake = %+v, want started, with no lots yet", b)
	}
}

// A lot that went into two orders' batches: one finished, one still dough.
func TestReadMadeFrom(t *testing.T) {
	const actual = `{"jobResponse": {"jobOrder": {"workRequest": {"id": "%s", "operationsRequest": {"id": "%s"}, "jobOrders": [
		{"dispatchStatus": "Completed", "workMaster": {"id": "mix-dough"}},
		{"dispatchStatus": "%s", "workMaster": {"id": "bake-bread"}}]}}}}`
	made, err := ReadMadeFrom(context.Background(), fakeGraph{data: `{"lot": {
		"id": "flour-lot-0001", "quantity": 100, "unitOfMeasure": "kg", "materialDefinition": {"label": "Flour"},
		"used": {"count": 3}, "materialActuals": [` +
		fmt.Sprintf(actual, "b-batch-02", "b", "Waiting") + "," +
		fmt.Sprintf(actual, "b-batch-01", "b", "Completed") + "," +
		fmt.Sprintf(actual, "a-batch-10", "a", "Completed") + `]}}`}, "flour-lot-0001")
	if err != nil {
		t.Fatal(err)
	}
	want := &MadeFrom{Lot: "flour-lot-0001", Material: "Flour", Left: 100, Unit: "kg", Total: 3, Orders: []MadeInOrder{
		{"b", []Batch{{"b-batch-01", 1, "finished", ""}, {"b-batch-02", 2, "dough", ""}}},
		{"a", []Batch{{"a-batch-10", 10, "finished", ""}}},
	}}
	if !reflect.DeepEqual(made, want) {
		t.Errorf("made from = %+v, want %+v", made, want)
	}
}

func TestHandlers(t *testing.T) {
	const trace = "/api/factory-view/batches/"
	const lot = "/api/factory-view/lots/"
	tests := []struct {
		path  string
		graph fakeGraph
		want  int
	}{
		{"/api/factory-view/state", fakeGraph{data: `{}`}, http.StatusOK},
		{"/api/factory-view/state", fakeGraph{err: errors.New("secret detail")}, http.StatusBadGateway},
		{trace + "o-batch-01/trace", fakeGraph{data: `{"batch": {"id": "o-batch-01"}}`}, http.StatusOK},
		{trace + "nope/trace", fakeGraph{data: `{"batch": null}`}, http.StatusNotFound},
		{trace + "a%20b/trace", fakeGraph{data: `{}`}, http.StatusBadRequest},
		{trace + "o-batch-01/trace", fakeGraph{err: errors.New("secret detail")}, http.StatusBadGateway},
		{lot + "flour-lot-0001/made-from", fakeGraph{data: `{"lot": {"id": "flour-lot-0001"}}`}, http.StatusOK},
		{lot + "nope/made-from", fakeGraph{data: `{"lot": null}`}, http.StatusNotFound},
		{lot + "a%20b/made-from", fakeGraph{data: `{}`}, http.StatusBadRequest},
		{lot + "flour-lot-0001/made-from", fakeGraph{err: errors.New("secret detail")}, http.StatusBadGateway},
	}
	for _, tt := range tests {
		mux := http.NewServeMux()
		mux.Handle("GET /api/factory-view/state", StateHandler(tt.graph))
		mux.Handle("GET /api/factory-view/batches/{id}/trace", TraceHandler(tt.graph))
		mux.Handle("GET /api/factory-view/lots/{id}/made-from", MadeFromHandler(tt.graph))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("GET", tt.path, nil))
		if rec.Code != tt.want {
			t.Errorf("GET %s: status %d, want %d", tt.path, rec.Code, tt.want)
		}
		if strings.Contains(rec.Body.String(), "secret") {
			t.Errorf("GET %s leaks the error: %s", tt.path, rec.Body)
		}
	}
}
