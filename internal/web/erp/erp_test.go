package erp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"testing"
	"time"

	"github.com/mattjustfyi/factory/internal/graph"
)

// fakeGraph records the orders it's sent and answers with the next error in
// errs, or none once errs runs out.
type fakeGraph struct {
	orders []map[string]any
	errs   []error
}

func (f *fakeGraph) Do(_ context.Context, _ string, vars map[string]any, _ any) error {
	f.orders = append(f.orders, vars["order"].(map[string]any))
	if len(f.errs) == 0 {
		return nil
	}
	err := f.errs[0]
	f.errs = f.errs[1:]
	return err
}

func testOrders(g Querier) *Orders {
	tails := []string{"aaaa", "bbbb", "cccc"}
	return &Orders{
		graph: g,
		now:   func() time.Time { return time.Date(2026, 12, 20, 15, 25, 1, 0, time.FixedZone("CET", 3600)) },
		tail:  func() string { t := tails[0]; tails = tails[1:]; return t },
	}
}

func TestNewID(t *testing.T) {
	// UTC, whatever the server's zone.
	got := NewID(time.Date(2026, 12, 20, 15, 25, 1, 0, time.FixedZone("CET", 3600)), "k3f9")
	if got != "order-20261220-142501.000-k3f9" {
		t.Errorf("NewID = %q", got)
	}
}

func TestNewIDSortsWithinASecond(t *testing.T) {
	// The page shows the order with the highest ID as the newest, so a later
	// order must sort after an earlier one in the same second, whatever their
	// random tails.
	t0 := time.Date(2026, 12, 20, 14, 25, 1, 5_000_000, time.UTC)
	earlier := NewID(t0, "zzzz")
	later := NewID(t0.Add(40*time.Millisecond), "aaaa")
	if later <= earlier {
		t.Errorf("%q sorts before %q", later, earlier)
	}
	if want := "order-20261220-142501.005-zzzz"; earlier != want {
		t.Errorf("NewID = %q, want %q", earlier, want)
	}
}

func TestRandomTail(t *testing.T) {
	re := regexp.MustCompile(`^[a-z0-9]{4}$`)
	for range 100 {
		if tail := randomTail(); !re.MatchString(tail) {
			t.Fatalf("randomTail = %q", tail)
		}
	}
}

func TestOrderInput(t *testing.T) {
	in := OrderInput("order-1")
	if in["quantity"] != 1000 || in["requestState"] != "Waiting" {
		t.Errorf("order = %v", in)
	}
	wrs := in["workRequests"].([]map[string]any)
	if len(wrs) != 10 {
		t.Fatalf("%d work requests, want 10", len(wrs))
	}
	total := 0
	for _, wr := range wrs {
		total += wr["quantity"].(int)
	}
	if total != 1000 {
		t.Errorf("batches add up to %d loaves, want 1000", total)
	}

	b3 := wrs[2]
	if b3["id"] != "order-1-batch-03" || b3["label"] != "Batch 3" {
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

func TestPlace(t *testing.T) {
	g := &fakeGraph{}
	id, err := testOrders(g).Place(context.Background())
	if err != nil || id != "order-20261220-142501.000-aaaa" || len(g.orders) != 1 {
		t.Errorf("Place = %q, %v after %d tries", id, err, len(g.orders))
	}
}

func TestPlaceRetriesTakenID(t *testing.T) {
	taken := graph.Errors{{Message: "id order-20261220-142501.000-aaaa already exists for field id inside type OperationsRequest"}}

	g := &fakeGraph{errs: []error{taken}}
	id, err := testOrders(g).Place(context.Background())
	if err != nil || id != "order-20261220-142501.000-bbbb" || len(g.orders) != 2 {
		t.Errorf("Place = %q, %v after %d tries", id, err, len(g.orders))
	}

	// Only one retry.
	g = &fakeGraph{errs: []error{taken, taken}}
	if _, err := testOrders(g).Place(context.Background()); err == nil || len(g.orders) != 2 {
		t.Errorf("Place = %v after %d tries, want an error after 2", err, len(g.orders))
	}

	// Other errors aren't retried.
	g = &fakeGraph{errs: []error{errors.New("connection refused")}}
	if _, err := testOrders(g).Place(context.Background()); err == nil || len(g.orders) != 1 {
		t.Errorf("Place = %v after %d tries, want an error after 1", err, len(g.orders))
	}
}

func TestHandler(t *testing.T) {
	rec := httptest.NewRecorder()
	testOrders(&fakeGraph{}).Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/erp/orders", nil))
	var body struct{ ID string }
	json.Unmarshal(rec.Body.Bytes(), &body)
	if rec.Code != http.StatusCreated || body.ID != "order-20261220-142501.000-aaaa" {
		t.Errorf("got %d %s", rec.Code, rec.Body)
	}

	// Dgraph's error stays in the log, not on the page.
	rec = httptest.NewRecorder()
	g := &fakeGraph{errs: []error{errors.New("secret detail")}}
	testOrders(g).Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/erp/orders", nil))
	if rec.Code != http.StatusBadGateway || regexp.MustCompile("secret").Match(rec.Body.Bytes()) {
		t.Errorf("got %d %s", rec.Code, rec.Body)
	}
}

func TestOrderInputUniqueIDs(t *testing.T) {
	seen := map[string]bool{}
	add := func(id any) {
		s := id.(string)
		if seen[s] {
			t.Errorf("ID %q used twice", s)
		}
		seen[s] = true
	}
	in := OrderInput("order-1")
	add(in["id"])
	for _, wr := range in["workRequests"].([]map[string]any) {
		add(wr["id"])
		for _, j := range wr["jobOrders"].([]map[string]any) {
			add(j["id"])
		}
	}
	if len(seen) != 31 {
		t.Errorf("%d IDs, want 31 (1 order, 10 batches, 20 jobs)", len(seen))
	}
}

// schemaFields reads graph/schema.graphql and returns each type's fields,
// with true for required (!) ones.
func schemaFields(t *testing.T) map[string]map[string]bool {
	t.Helper()
	raw, err := os.ReadFile("../../../graph/schema.graphql")
	if err != nil {
		t.Fatal(err)
	}
	types := map[string]map[string]bool{}
	typeRe := regexp.MustCompile(`(?ms)^type (\w+) \{(.*?)^\}`)
	fieldRe := regexp.MustCompile(`(?m)^\s+(\w+): (\[?\w+\]?)(!?)`)
	for _, m := range typeRe.FindAllStringSubmatch(string(raw), -1) {
		fields := map[string]bool{}
		for _, f := range fieldRe.FindAllStringSubmatch(m[2], -1) {
			fields[f[1]] = f[3] == "!"
		}
		types[m[1]] = fields
	}
	return types
}

// The order's input must use the schema's field names and set every required
// field, so a typo or a new required field fails here rather than on the
// first press against Dgraph.
func TestOrderInputMatchesSchema(t *testing.T) {
	types := schemaFields(t)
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

	in := OrderInput("order-1")
	check("OperationsRequest", in)
	wr := in["workRequests"].([]map[string]any)[0]
	check("WorkRequest", wr)
	job := wr["jobOrders"].([]map[string]any)[0]
	check("JobOrder", job)
	if _, ok := types["WorkMaster"]["id"]; !ok || len(job["workMaster"].(map[string]any)) != 1 {
		t.Errorf("job order's workMaster = %v, want a reference by id", job["workMaster"])
	}
}
