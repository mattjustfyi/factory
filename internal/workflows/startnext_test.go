package workflows

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// jobGraph answers the next job query with orders, and keeps each job's
// machine in claims for the claim and clear requests. A job not in claims
// isn't in the graph.
type jobGraph struct {
	orders []openOrder
	claims map[string]string
	err    error
}

func (f *jobGraph) Do(_ context.Context, query string, vars map[string]any, out any) error {
	if f.err != nil {
		return f.err
	}
	var data any
	switch query {
	case nextQuery:
		// Line 1 and line 2 each have a mixer and an oven, such as mixer-1.
		class, n, _ := strings.Cut(vars["equipment"].(string), "-")
		data = map[string]any{
			"machine": map[string]any{"equipmentClass": reference{class}, "parent": reference{"line-" + n}},
			"orders":  f.orders,
		}
	case claimMutation:
		job, uids := vars["jobOrder"].(string), 0
		if machine, ok := f.claims[job]; ok && machine == "" {
			f.claims[job], uids = vars["equipment"].(string), 1
		}
		data = map[string]any{"updateJobOrder": map[string]any{"numUids": uids}}
	case claimedQuery:
		var found any
		if machine, ok := f.claims[vars["jobOrder"].(string)]; ok {
			found = map[string]any{"equipment": reference{machine}}
		}
		data = map[string]any{"getJobOrder": found}
	case clearMutation:
		if job := vars["jobOrder"].(string); f.claims[job] == vars["equipment"] {
			f.claims[job] = ""
		}
		return nil
	default:
		return fmt.Errorf("unexpected query: %s", query)
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}

// job makes one job order. machine is empty for a job that hasn't been sent.
func job(id, workMaster, status, machine string) openJob {
	j := openJob{ID: id, DispatchStatus: status}
	j.WorkMaster.ID = workMaster
	j.WorkMaster.EquipmentClass.ID = map[string]string{mixWorkMaster: "mixer", bakeWorkMaster: "oven"}[workMaster]
	if machine != "" {
		raw := fmt.Sprintf(`{"id":%q,"parent":{"id":"line-%s"}}`, machine, machine[len(machine)-1:])
		if err := json.Unmarshal([]byte(raw), &j.Equipment); err != nil {
			panic(err)
		}
	}
	return j
}

// twoJobs is batch n of an order, with its mix and bake jobs' states.
func twoJobs(order string, n int, mixStatus, mixer, bakeStatus, oven string) batch {
	id := batchID(order, n)
	return batch{ID: id, JobOrders: []openJob{
		job(id+"-mix", mixWorkMaster, mixStatus, mixer),
		job(id+"-bake", bakeWorkMaster, bakeStatus, oven),
	}}
}

func untouched(order string, n int) batch { return twoJobs(order, n, "Waiting", "", "Waiting", "") }

func mixed(order string, n int) batch {
	return twoJobs(order, n, "Completed", "mixer-1", "Waiting", "")
}

func order(state string, batches ...batch) openOrder {
	return openOrder{RequestState: state, WorkRequests: batches}
}

func TestNext(t *testing.T) {
	for _, tt := range []struct {
		name      string
		equipment string
		orders    []openOrder
		want      string
	}{
		{name: "no orders", equipment: "mixer-1"},
		{name: "free mixer, first batch", equipment: "mixer-1",
			orders: []openOrder{order("Waiting", untouched("a", 2), untouched("a", 1))},
			want:   "a-batch-01-mix"},
		{name: "batch 99 before batch 100", equipment: "mixer-1",
			orders: []openOrder{order("Running", untouched("a", 100), untouched("a", 99))},
			want:   "a-batch-99-mix"},
		{name: "mixer with a job sent", equipment: "mixer-1",
			orders: []openOrder{order("Waiting",
				twoJobs("a", 1, "Waiting", "mixer-1", "Waiting", ""), untouched("a", 2))}},
		{name: "mixer with a job running", equipment: "mixer-1",
			orders: []openOrder{order("Running",
				twoJobs("a", 1, "Running", "mixer-1", "Waiting", ""), untouched("a", 2))}},
		{name: "mixer's last job completed", equipment: "mixer-1",
			orders: []openOrder{order("Running", mixed("a", 1), untouched("a", 2))},
			want:   "a-batch-02-mix"},
		{name: "oven, dough ready", equipment: "oven-1",
			orders: []openOrder{order("Running", mixed("a", 1))},
			want:   "a-batch-01-bake"},
		{name: "oven, dough not ready", equipment: "oven-1",
			orders: []openOrder{order("Running", twoJobs("a", 1, "Running", "mixer-1", "Waiting", ""))}},
		{name: "oven, dough on the other line", equipment: "oven-2",
			orders: []openOrder{order("Running", mixed("a", 1))}},
		{name: "two orders waiting, oldest first", equipment: "mixer-1",
			orders: []openOrder{order("Waiting", untouched("a", 1)), order("Waiting", untouched("b", 1))},
			want:   "a-batch-01-mix"},
		{name: "running order before an older waiting one", equipment: "mixer-1",
			orders: []openOrder{order("Waiting", untouched("a", 1)), order("Running", untouched("b", 1))},
			want:   "b-batch-01-mix"},
		{name: "sent job in another order", equipment: "mixer-1",
			orders: []openOrder{order("Waiting", untouched("a", 1)),
				order("Waiting", twoJobs("b", 1, "Waiting", "mixer-1", "Waiting", ""))}},
		{name: "current order all sent, next one waits", equipment: "mixer-1",
			orders: []openOrder{order("Running", mixed("a", 1)), order("Waiting", untouched("b", 1))}},
		// The query leaves held orders out, and a held order has no batches.
		{name: "order with no batches", equipment: "mixer-1", orders: []openOrder{order("Waiting")}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := New(&jobGraph{orders: tt.orders}).Next(context.Background(), tt.equipment)
			want := Job{}
			if tt.want != "" {
				want = Job{ID: tt.want, Equipment: tt.equipment}
			}
			if err != nil || got != want {
				t.Errorf("Next = %+v, %v, want %+v", got, err, want)
			}
		})
	}
}

func TestClaim(t *testing.T) {
	ctx := context.Background()
	g := &jobGraph{claims: map[string]string{"j": ""}}
	s := New(g)
	mine, theirs := Job{ID: "j", Equipment: "mixer-1"}, Job{ID: "j", Equipment: "mixer-2"}
	claim := func(name string, j Job, want bool) {
		if got, err := s.Claim(ctx, j); err != nil || got != want {
			t.Errorf("%s: claim = %v, %v, want %v", name, got, err, want)
		}
	}

	claim("free job", mine, true)
	claim("tried again", mine, true)
	claim("another machine", theirs, false)
	claim("job gone", Job{ID: "gone", Equipment: "mixer-1"}, false)

	// A busy machine's claim is taken off, so the job can be picked again.
	if err := s.Clear(ctx, mine); err != nil || g.claims["j"] != "" {
		t.Errorf("clear: %v, claims = %v", err, g.claims)
	}
	claim("after clear", theirs, true)

	g.err = errors.New("connection refused")
	if _, err := s.Claim(ctx, mine); !errors.Is(err, g.err) {
		t.Errorf("graph down: err = %v", err)
	}
}
