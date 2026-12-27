package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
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
		"running": [], "next": [], "finished": [], "waiting": [], "past": [], "newest": []}`}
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

	// No orders reads as nulls and empty lists.
	got, _ := json.Marshal(state)
	var raw map[string]json.RawMessage
	json.Unmarshal(got, &raw)
	if string(raw["order"]) != "null" || string(raw["newestOrder"]) != "null" ||
		string(raw["waitingOrders"]) != "[]" || string(raw["pastOrders"]) != "[]" {
		t.Errorf("JSON = %s", got)
	}
}

func TestReadStateWithOrder(t *testing.T) {
	g := fakeGraph{data: `{
		"running": [{"id": "order-2", "label": "1,000 loaves", "quantity": 1000, "requestState": "Running",
			"workRequests": [{"id": "order-2-batch-01", "label": "Batch 1", "quantity": 100, "jobOrders": [
				{"id": "order-2-batch-01-bake", "workMaster": {"id": "bake-bread"}, "dispatchStatus": "Waiting"},
				{"id": "order-2-batch-01-mix", "workMaster": {"id": "mix-dough"}, "dispatchStatus": "Completed"}]}]}],
		"next": [{"id": "order-3", "requestState": "Waiting"}],
		"finished": [{"id": "order-1", "requestState": "Completed"}],
		"waiting": [{"id": "order-3", "requestState": "Waiting"}],
		"past": [{"id": "order-1", "requestState": "Completed"}],
		"newest": [{"id": "order-3", "requestState": "Waiting"}]}`}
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
	if len(state.Waiting) != 1 || state.Waiting[0].ID != "order-3" {
		t.Errorf("waiting = %+v", state.Waiting)
	}
	if len(state.Past) != 1 || state.Past[0].State != "Completed" {
		t.Errorf("past = %+v", state.Past)
	}
	if state.Newest == nil || state.Newest.ID != "order-3" {
		t.Errorf("newest = %+v", state.Newest)
	}
}

// With nothing running, the next waiting order is the one shown, and it isn't
// listed as waiting too.
func TestReadStateNothingRunning(t *testing.T) {
	g := fakeGraph{data: `{
		"next": [{"id": "order-2", "requestState": "Waiting"}],
		"finished": [{"id": "order-1", "requestState": "Completed"}],
		"waiting": [{"id": "order-2"}, {"id": "order-3"}],
		"past": [{"id": "order-1"}]}`}
	state, err := ReadState(context.Background(), g)
	if err != nil {
		t.Fatal(err)
	}
	if state.Order == nil || state.Order.ID != "order-2" {
		t.Fatalf("order = %+v, want order-2", state.Order)
	}
	if len(state.Waiting) != 1 || state.Waiting[0].ID != "order-3" || len(state.Past) != 1 {
		t.Errorf("waiting = %+v, past = %+v", state.Waiting, state.Past)
	}
}

// With nothing running or waiting, the last finished order is shown, and the
// past list has the 10 others.
func TestReadStateAllFinished(t *testing.T) {
	past := []string{}
	for i := 20; i > 9; i-- {
		past = append(past, fmt.Sprintf(`{"id": "order-%d"}`, i))
	}
	g := fakeGraph{data: `{"finished": [{"id": "order-20", "requestState": "Completed"}],
		"past": [` + strings.Join(past, ",") + `]}`}
	state, err := ReadState(context.Background(), g)
	if err != nil {
		t.Fatal(err)
	}
	if state.Order == nil || state.Order.ID != "order-20" {
		t.Fatalf("order = %+v, want order-20", state.Order)
	}
	if len(state.Past) != 10 || state.Past[0].ID != "order-19" || state.Past[9].ID != "order-10" {
		t.Errorf("past = %+v", state.Past)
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

// Each mark the hub leaves on a job reaches the page, with the machine's name,
// except on a completed job.
func TestReadStateProblems(t *testing.T) {
	tests := []struct{ status, problem, want string }{
		{"Running", "Late", "Late"},
		{"Running", "Stuck", "Stuck"},
		{"Waiting", "NotResponding", "NotResponding"},
		{"Completed", "Stuck", ""},
	}
	for _, tt := range tests {
		g := fakeGraph{data: `{"running": [{"id": "order-1", "workRequests": [{"id": "order-1-batch-01", "jobOrders": [
			{"id": "order-1-batch-01-mix", "workMaster": {"id": "mix-dough"}, "dispatchStatus": "` + tt.status + `",
				"problem": "` + tt.problem + `", "equipment": {"id": "mixer-1", "label": "Mixer 1"}}]}]}]}`}
		state, err := ReadState(context.Background(), g)
		if err != nil {
			t.Fatal(err)
		}
		job := state.Order.Batches[0].Jobs[0]
		if job.Problem != tt.want || job.Machine != "Mixer 1" {
			t.Errorf("%s job marked %s: got %+v", tt.status, tt.problem, job)
		}
	}
}
