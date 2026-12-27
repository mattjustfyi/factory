package dispatch

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// status asks a fake machine that answers with code and body.
func status(t *testing.T, code int, body string) (Status, error) {
	t.Helper()
	machine := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/status" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		w.WriteHeader(code)
		w.Write([]byte(body))
	}))
	defer machine.Close()

	s := New()
	s.address = func(string) string { return machine.URL }
	return s.Status(context.Background(), "mixer-1")
}

func TestStatus(t *testing.T) {
	got, err := status(t, http.StatusOK,
		`{"equipment":"mixer-1","state":"done","jobOrder":"job-1","finished":"2026-12-27T10:00:05.5Z"}`)
	want := Status{"done", "job-1", time.Date(2026, 12, 27, 10, 0, 5, 500_000_000, time.UTC)}
	if err != nil || got != want {
		t.Errorf("got %+v, %v, want %+v", got, err, want)
	}

	// None of these is an answer.
	for name, answer := range map[string]struct {
		code int
		body string
	}{
		"error":    {http.StatusInternalServerError, `{"state":"idle"}`},
		"not JSON": {http.StatusOK, `ok`},
		"no state": {http.StatusOK, `{}`},
	} {
		if _, err := status(t, answer.code, answer.body); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestStatusNoAnswer(t *testing.T) {
	machine := httptest.NewServer(http.NotFoundHandler())
	machine.Close()

	s := New()
	s.address = func(string) string { return machine.URL }
	if _, err := s.Status(context.Background(), "mixer-1"); err == nil {
		t.Error("no error")
	}
}
