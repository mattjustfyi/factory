package graph

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeDgraph signs in "hub" with "right", and answers each query with answer.
// Only the newest token works.
type fakeDgraph struct {
	*httptest.Server
	answer func(query string, vars map[string]any) string

	mu      sync.Mutex
	down    bool
	logins  int
	bodies  []string // of the queries that had a good token
	expired bool     // the newest token has stopped working
}

func newFakeDgraph(t *testing.T) *fakeDgraph {
	f := &fakeDgraph{answer: func(string, map[string]any) string { return `{"data": {}}` }}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.down {
			http.Error(w, "nope", http.StatusServiceUnavailable)
			return
		}
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Query     string         `json:"query"`
			Variables map[string]any `json:"variables"`
		}
		if err := json.Unmarshal(body, &req); err != nil || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("got %s %s: %v", r.Header.Get("Content-Type"), body, err)
		}
		switch r.URL.Path {
		case "/admin":
			f.logins++
			if req.Variables["user"] != "hub" || req.Variables["password"] != "right" {
				io.WriteString(w, `{"errors": [{"message": "invalid username or password"}], "data": {"login": null}}`)
				return
			}
			f.expired = false
			fmt.Fprintf(w, `{"data": {"login": {"response": {"accessJWT": "token-%d"}}}}`, f.logins)
		case "/graphql":
			if f.expired || r.Header.Get("X-Dgraph-AccessToken") != fmt.Sprintf("token-%d", f.logins) {
				io.WriteString(w, `{"errors": [{"message": "`+msgBadToken+`"}]}`)
				return
			}
			f.bodies = append(f.bodies, string(body))
			io.WriteString(w, f.answer(req.Query, req.Variables))
		default:
			t.Errorf("got %s", r.URL.Path)
		}
	}))
	t.Cleanup(f.Close)
	return f
}

func TestDo(t *testing.T) {
	f := newFakeDgraph(t)
	f.answer = func(query string, vars map[string]any) string {
		if query == "bad" {
			return `{"data": null, "errors": [{"message": "one"}, {"message": "two"}]}`
		}
		return `{"data": {"getEquipment": {"id": "` + vars["id"].(string) + `"}}}`
	}
	c := New(f.URL+"/", "hub", "right")

	var out struct {
		GetEquipment struct{ ID string } `json:"getEquipment"`
	}
	if err := c.Do(context.Background(), "q", map[string]any{"id": "mixer-1"}, &out); err != nil {
		t.Fatal(err)
	}
	if out.GetEquipment.ID != "mixer-1" {
		t.Errorf("id = %q", out.GetEquipment.ID)
	}

	err := c.Do(context.Background(), "bad", nil, &out)
	var gqlErrs Errors
	if !errors.As(err, &gqlErrs) || len(gqlErrs) != 2 || err.Error() != "graphql: one; two" {
		t.Errorf("err = %v", err)
	}
	if Refused(err) {
		t.Error("an ordinary error counts as refused")
	}
	if f.logins != 1 {
		t.Errorf("signed in %d times, want 1", f.logins)
	}
}

func TestTokenIsReplaced(t *testing.T) {
	f := newFakeDgraph(t)
	c := New(f.URL, "hub", "right")
	now := time.Now()
	c.now = func() time.Time { return now }
	do := func(wantLogins int) {
		t.Helper()
		if err := c.Do(context.Background(), "q", nil, nil); err != nil {
			t.Error(err)
		}
		if f.logins != wantLogins {
			t.Errorf("signed in %d times, want %d", f.logins, wantLogins)
		}
	}
	do(1)
	f.expired = true
	do(2) // refused, so it signs in and tries again
	now = now.Add(tokenLife)
	do(3) // old, so it signs in first
	do(3)
	if len(f.bodies) != 4 {
		t.Errorf("ran %d queries, want 4", len(f.bodies))
	}
}

func TestSignsInOnceForManyRequests(t *testing.T) {
	f := newFakeDgraph(t)
	c := New(f.URL, "hub", "right")
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			if err := c.Do(context.Background(), "q", nil, nil); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if f.logins != 1 {
		t.Errorf("signed in %d times, want 1", f.logins)
	}
}

func TestWrongPassword(t *testing.T) {
	f := newFakeDgraph(t)
	err := New(f.URL, "hub", "wrong-one").Do(context.Background(), "q", nil, nil)
	if err == nil || !strings.Contains(err.Error(), "as hub") || strings.Contains(err.Error(), "wrong-one") {
		t.Errorf("err = %v, want one naming the user and not the password", err)
	}
	if len(f.bodies) != 0 {
		t.Error("ran a query without signing in")
	}
}

func TestDgraphStartsLate(t *testing.T) {
	f := newFakeDgraph(t)
	f.down = true
	c := New(f.URL, "hub", "right")
	if err := c.Do(context.Background(), "q", nil, nil); err == nil {
		t.Error("want an error while Dgraph is down")
	}
	f.down = false
	if err := c.Do(context.Background(), "q", nil, nil); err != nil {
		t.Errorf("once it's up: %v", err)
	}
}

func TestRefused(t *testing.T) {
	f := newFakeDgraph(t)
	f.answer = func(string, map[string]any) string {
		return `{"errors": [{"message": "mutation updateMaterialLot failed because Dgraph execution failed because rpc error: code = PermissionDenied desc = unauthorized to mutate following predicates: MaterialLot.quantity \n"}]}`
	}
	if err := New(f.URL, "hub", "right").Do(context.Background(), "q", nil, nil); !Refused(err) {
		t.Errorf("err = %v, want a refusal", err)
	}
	if len(f.bodies) != 1 {
		t.Errorf("tried %d times, want 1", len(f.bodies))
	}
}

// The label goes first, as Dgraph's audit log cuts long requests short.
func TestSource(t *testing.T) {
	f := newFakeDgraph(t)
	c := New(f.URL, "hub", "right")
	c.Do(WithSource(context.Background(), "page-erp"), "q", nil, nil)
	c.Do(WithSource(context.Background(), ""), "q", nil, nil)
	if len(f.bodies) != 2 || !strings.HasPrefix(f.bodies[0], `{"extensions":{"source":"page-erp"}`) || strings.Contains(f.bodies[1], "extensions") {
		t.Errorf("sent %q", f.bodies)
	}
}
