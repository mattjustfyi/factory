package floor

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const job = "order-20261227-142501.000-k3f9-batch-03-mix"

// fakeGraph answers with data, or an error, and keeps the job asked for.
type fakeGraph struct {
	data  string
	err   error
	asked []any
}

func (f *fakeGraph) Do(_ context.Context, _ string, vars map[string]any, out any) error {
	f.asked = append(f.asked, vars["job"])
	if f.err != nil {
		return f.err
	}
	return json.Unmarshal([]byte(f.data), out)
}

func marked(problem string) *fakeGraph {
	return &fakeGraph{data: `{"getJobOrder": {"id": "` + job + `", "problem": ` + problem + `}}`}
}

// press presses the button for id, with Restate answering status. It returns
// the web app's answer and the requests Restate got.
func press(t *testing.T, g Querier, id string, status int) (*httptest.ResponseRecorder, []string) {
	t.Helper()
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got = append(got, strings.Join([]string{r.Method, r.URL.Path,
			r.Header.Get("Content-Type"), r.Header.Get("Idempotency-Key"), r.Header.Get("Factory-Source"), string(body)}, "|"))
		w.WriteHeader(status)
		io.WriteString(w, "secret detail")
	}))
	defer srv.Close()

	mux := http.NewServeMux()
	mux.Handle("POST /api/floor/jobs/{id}/send-again", New(srv.URL, g).Handler())
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/floor/jobs/"+id+"/send-again", nil))
	return rec, got
}

// The request is the one the data hub expects (the stage 6b plan): no input
// and no idempotency key, and a label saying where it came from.
func TestStuckJobIsSent(t *testing.T) {
	g := marked(`"Stuck"`)
	rec, got := press(t, g, job, http.StatusAccepted)
	if rec.Code != http.StatusAccepted {
		t.Errorf("got %d %s", rec.Code, rec.Body)
	}
	want := "POST|/restate/send/JobCheck/" + job + "/SendAgain|||page-floor|"
	if len(got) != 1 || got[0] != want {
		t.Errorf("Restate got %q, want %q", got, want)
	}
	if len(g.asked) != 1 || g.asked[0] != job {
		t.Errorf("graph asked for %v", g.asked)
	}
}

func TestNothingStuck(t *testing.T) {
	for name, g := range map[string]*fakeGraph{
		"no mark":        marked(`null`),
		"late":           marked(`"Late"`),
		"not responding": marked(`"NotResponding"`),
		"no such job":    {data: `{"getJobOrder": null}`},
	} {
		t.Run(name, func(t *testing.T) {
			rec, got := press(t, g, job, http.StatusAccepted)
			if rec.Code != http.StatusConflict || len(got) != 0 {
				t.Errorf("got %d, Restate got %q; want 409 and nothing sent", rec.Code, got)
			}
		})
	}
}

func TestNotAJobID(t *testing.T) {
	for _, id := range []string{
		"mixer-1",
		"order-1-batch-01-dough",
		"order-1-batch-01-mix%2F..%2Fx",
		"order-1%22%7D-batch-01-mix",
		strings.Repeat("a", 200) + "-batch-01-mix",
	} {
		g := marked(`"Stuck"`)
		rec, got := press(t, g, id, http.StatusAccepted)
		if rec.Code != http.StatusBadRequest || len(g.asked) != 0 || len(got) != 0 {
			t.Errorf("%q: got %d, graph asked %v, Restate got %q", id, rec.Code, g.asked, got)
		}
	}
}

func TestGraphDown(t *testing.T) {
	rec, got := press(t, &fakeGraph{err: errors.New("secret detail")}, job, http.StatusAccepted)
	if rec.Code != http.StatusBadGateway || len(got) != 0 || strings.Contains(rec.Body.String(), "secret") {
		t.Errorf("got %d %s, Restate got %q", rec.Code, rec.Body, got)
	}
}

func TestRestateRefuses(t *testing.T) {
	rec, got := press(t, marked(`"Stuck"`), job, http.StatusNotFound)
	if rec.Code != http.StatusBadGateway || len(got) != 1 || strings.Contains(rec.Body.String(), "secret") {
		t.Errorf("got %d %s after %d tries", rec.Code, rec.Body, len(got))
	}
}
