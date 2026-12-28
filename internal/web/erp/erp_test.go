package erp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// sent is one request the fake Restate got.
type sent struct {
	method, path, key, source, contentType, body string
}

// fakeGraph says there are this many unfinished orders, up to the limit it's
// asked for, or fails.
type fakeGraph struct {
	unfinished int
	err        error
}

func (f *fakeGraph) Do(_ context.Context, _ string, vars map[string]any, out any) error {
	if f.err != nil {
		return f.err
	}
	orders := make([]map[string]string, min(f.unfinished, vars["limit"].(int)))
	data, err := json.Marshal(map[string]any{"unfinished": orders})
	if err != nil {
		return err
	}
	return json.Unmarshal(data, out)
}

// fakeRestate answers each request with the next status in statuses, where 0
// means hanging up without an answer. The returned func gives the requests so far.
func fakeRestate(t *testing.T, statuses ...int) (*Orders, func() []sent) {
	t.Helper()
	// Hanging up leaves nothing to order the server's writes before the test's
	// reads, so both take the lock.
	var mu sync.Mutex
	var got []sent
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		got = append(got, sent{r.Method, r.URL.Path, r.Header.Get("Idempotency-Key"), r.Header.Get("Factory-Source"), r.Header.Get("Content-Type"), string(body)})
		if len(statuses) == 0 {
			t.Error("one request too many")
			return
		}
		status := statuses[0]
		statuses = statuses[1:]
		if status == 0 {
			panic(http.ErrAbortHandler)
		}
		w.WriteHeader(status)
		io.WriteString(w, "secret detail")
	}))
	t.Cleanup(srv.Close)

	o := New(srv.URL, &fakeGraph{})
	o.now = func() time.Time { return time.Date(2026, 12, 20, 15, 25, 1, 0, time.FixedZone("CET", 3600)) }
	o.tail = func() string { return "aaaa" }
	return o, func() []sent {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(got)
	}
}

func press(o *Orders) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	o.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/erp/orders", nil))
	return rec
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

// The request is the one the data hub expects (the stage 5 plan).
func TestHandlerAccepted(t *testing.T) {
	o, got := fakeRestate(t, http.StatusAccepted)
	rec := press(o)

	const id = "order-20261220-142501.000-aaaa"
	if rec.Code != http.StatusAccepted || strings.TrimSpace(rec.Body.String()) != `{"id":"`+id+`"}` {
		t.Errorf("got %d %s", rec.Code, rec.Body)
	}
	want := sent{http.MethodPost, "/restate/send/Order/" + id + "/Start", id, "page-erp", "application/json", `{"quantity":1000}`}
	if len(got()) != 1 || got()[0] != want {
		t.Errorf("Restate got %+v, want %+v", got(), want)
	}
}

func TestHandlerRefused(t *testing.T) {
	o, got := fakeRestate(t, http.StatusNotFound)
	rec := press(o)

	// Restate's answer stays in the log, not on the page.
	if rec.Code != http.StatusBadGateway || strings.Contains(rec.Body.String(), "secret") {
		t.Errorf("got %d %s", rec.Code, rec.Body)
	}
	if len(got()) != 1 {
		t.Errorf("%d tries, want 1: Restate answered", len(got()))
	}
}

func TestHandlerNoAnswer(t *testing.T) {
	// The second try is the same order, with the same key.
	o, got := fakeRestate(t, 0, http.StatusAccepted)
	if rec := press(o); rec.Code != http.StatusAccepted {
		t.Errorf("got %d %s", rec.Code, rec.Body)
	}
	if len(got()) != 2 || got()[0] != got()[1] {
		t.Errorf("Restate got %+v, want the same request twice", got())
	}

	// Only one retry.
	o, got = fakeRestate(t, 0, 0)
	if rec := press(o); rec.Code != http.StatusBadGateway || len(got()) != 2 {
		t.Errorf("got %d after %d tries, want 502 after 2", rec.Code, len(got()))
	}
}

func TestHandlerQueue(t *testing.T) {
	tests := []struct {
		name  string
		graph fakeGraph
		want  int
	}{
		{"room for one more", fakeGraph{unfinished: 3}, http.StatusAccepted},
		{"full", fakeGraph{unfinished: 4}, http.StatusConflict},
		{"over full", fakeGraph{unfinished: 9}, http.StatusConflict},
		{"graph down", fakeGraph{err: errors.New("no graph")}, http.StatusAccepted},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			statuses := []int{}
			if tt.want == http.StatusAccepted {
				statuses = append(statuses, http.StatusAccepted)
			}
			o, got := fakeRestate(t, statuses...)
			o.graph = &tt.graph
			if rec := press(o); rec.Code != tt.want {
				t.Errorf("got %d %s, want %d", rec.Code, rec.Body, tt.want)
			}
			// A refused order isn't sent.
			if len(got()) != len(statuses) {
				t.Errorf("Restate got %d requests, want %d", len(got()), len(statuses))
			}
		})
	}
}
