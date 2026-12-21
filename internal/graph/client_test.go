package graph

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDo(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/graphql" || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("got %s %s", r.URL.Path, r.Header.Get("Content-Type"))
		}
		var req struct {
			Query     string         `json:"query"`
			Variables map[string]any `json:"variables"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		if req.Query == "bad" {
			w.Write([]byte(`{"data": null, "errors": [{"message": "one"}, {"message": "two"}]}`))
			return
		}
		w.Write([]byte(`{"data": {"getEquipment": {"id": "` + req.Variables["id"].(string) + `"}}}`))
	}))
	defer srv.Close()
	c := New(srv.URL + "/")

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
}

func TestDoHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	if err := New(srv.URL).Do(context.Background(), "q", nil, nil); err == nil {
		t.Error("want an error")
	}
}
