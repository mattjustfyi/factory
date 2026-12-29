package factoryfloor

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAddress(t *testing.T) {
	if got := address("mixer-1"); got != "http://mixer-1:8081/status" {
		t.Errorf("address %q", got)
	}
}

// One machine answers, one is broken, one isn't there and one says more than
// the page should see. The page gets every machine either way.
func TestMachines(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/mixer-1":
			io.WriteString(w, `{"equipment":"mixer-1","state":"running","jobOrder":"job-1","elapsedSeconds":2,"jobSeconds":5,"jobsFinished":1,
				"messages":[{"message":{"equipment":"mixer-1","time":"2026-12-29T14:25:01.042Z","properties":{"state":"running","jobOrder":"job-1"}},"outcome":"confirmed"}]}`)
		case "/oven-1":
			http.Error(w, "broken", http.StatusInternalServerError)
		case "/oven-2":
			io.WriteString(w, `{"equipment":"oven-2","state":"idle","secret":"not for the page"}`)
		}
	}))
	defer srv.Close()
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()

	h := handler(func(id string) string {
		if id == "mixer-2" {
			return gone.URL
		}
		return srv.URL + "/" + id
	})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/factory-floor/machines", nil))

	body := rec.Body.String()
	if strings.Contains(body, "not for the page") {
		t.Errorf("passes on unknown fields: %s", body)
	}
	var got struct{ Machines []Machine }
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	answered := map[string]bool{}
	for _, m := range got.Machines {
		answered[m.Equipment] = m.Status != nil
	}
	want := map[string]bool{"mixer-1": true, "oven-1": false, "mixer-2": false, "oven-2": true}
	for id, w := range want {
		if a, ok := answered[id]; !ok || a != w {
			t.Errorf("%s: listed %v, answered %v, want answered %v", id, ok, a, w)
		}
	}
	m := got.Machines[0].Status
	if m.JobOrder != "job-1" || m.JobsFinished != 1 || len(m.Messages) != 1 || m.Messages[0].Outcome != "confirmed" {
		t.Errorf("mixer-1: %+v", m)
	}
}
