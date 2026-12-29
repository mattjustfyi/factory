package history

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func get(h http.Handler, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
	return rec
}

func TestHandler(t *testing.T) {
	var asked string
	audit := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r.Method + " " + r.URL.String()
		if r.URL.Query().Get("id") == "nothing" {
			http.Error(w, "nothing recorded with that ID", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"commits":[]}`))
	}))
	h := Handler(audit.URL+"/", "/history")

	rec := get(h, "/api/audit/history?id=a%26b%2F..&readings=true&other=x")
	if rec.Code != 200 || rec.Body.String() != `{"commits":[]}` || rec.Header().Get("Content-Type") != "application/json" {
		t.Errorf("got %d %s", rec.Code, rec.Body)
	}
	if want := "GET /history?id=a%26b%2F..&readings=true"; asked != want {
		t.Errorf("asked %q, want %q", asked, want)
	}
	if rec := get(h, "/api/audit/history?id=nothing"); rec.Code != http.StatusNotFound {
		t.Errorf("unknown ID: %d, want 404", rec.Code)
	}
	audit.Close()
	if rec := get(h, "/api/audit/history?id=a"); rec.Code != http.StatusBadGateway || strings.Contains(rec.Body.String(), "127.0.0.1") {
		t.Errorf("audit service down: %d %s", rec.Code, rec.Body)
	}
}
