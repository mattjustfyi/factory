package hub

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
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

func TestProgress(t *testing.T) {
	tests := []struct{ mix, bake, want string }{
		{"Waiting", "Waiting", "waiting"},
		{"Running", "Waiting", "mixing"},
		{"Completed", "Waiting", "mixed"},
		{"Completed", "Running", "baking"},
		{"Completed", "Completed", "done"},
		{"", "", "waiting"},
	}
	for _, tt := range tests {
		if got := Progress(tt.mix, tt.bake); got != tt.want {
			t.Errorf("Progress(%q, %q) = %q, want %q", tt.mix, tt.bake, got, tt.want)
		}
	}
}

func TestReadStateNoOrders(t *testing.T) {
	g := fakeGraph{data: `{
		"machines": [{"id": "mixer-1", "label": "Mixer 1", "equipmentClass": {"id": "mixer"},
			"properties": [{"classProperty": {"label": "state"}, "value": "idle"}]}],
		"newest": [], "earlier": []}`}
	state, err := ReadState(context.Background(), g)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Machines) != 1 || state.Machines[0].Class != "mixer" || state.Machines[0].Properties["state"] != "idle" {
		t.Errorf("machines = %+v", state.Machines)
	}
	if state.Order != nil {
		t.Errorf("order = %+v, want none", state.Order)
	}

	// No orders reads as null and an empty list, not two nulls.
	got, _ := json.Marshal(state)
	var raw map[string]json.RawMessage
	json.Unmarshal(got, &raw)
	if string(raw["order"]) != "null" || string(raw["earlierOrders"]) != "[]" {
		t.Errorf("JSON = %s", got)
	}
}

func TestReadStateWithOrder(t *testing.T) {
	g := fakeGraph{data: `{
		"machines": [],
		"newest": [{"id": "order-2", "label": "1,000 loaves", "quantity": 1000, "requestState": "Running",
			"workRequests": [{"id": "order-2-batch-01", "label": "Batch 1", "quantity": 100, "jobOrders": [
				{"id": "order-2-batch-01-bake", "workMaster": {"id": "bake-bread"}, "dispatchStatus": "Waiting"},
				{"id": "order-2-batch-01-mix", "workMaster": {"id": "mix-dough"}, "dispatchStatus": "Completed"}]}]}],
		"earlier": [{"id": "order-1", "label": "1,000 loaves", "requestState": "Completed"}]}`}
	state, err := ReadState(context.Background(), g)
	if err != nil {
		t.Fatal(err)
	}
	if state.Order == nil || state.Order.ID != "order-2" || len(state.Order.Batches) != 1 {
		t.Fatalf("order = %+v", state.Order)
	}
	if b := state.Order.Batches[0]; b.Progress != "mixed" || len(b.Jobs) != 2 {
		t.Errorf("batch = %+v", b)
	}
	if len(state.Earlier) != 1 || state.Earlier[0].State != "Completed" {
		t.Errorf("earlier = %+v", state.Earlier)
	}
}

func TestStateHandlerHidesErrors(t *testing.T) {
	rec := httptest.NewRecorder()
	StateHandler(fakeGraph{err: errors.New("secret detail")}).ServeHTTP(rec, httptest.NewRequest("GET", "/api/state", nil))
	if rec.Code != http.StatusBadGateway {
		t.Errorf("status = %d", rec.Code)
	}
	if body := rec.Body.String(); body != "couldn't read the graph\n" {
		t.Errorf("body = %q", body)
	}
}
