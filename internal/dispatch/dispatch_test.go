package dispatch

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// send sends a job to a fake machine that answers every request with status.
func send(t *testing.T, status int) error {
	t.Helper()
	machine := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.Method != http.MethodPost || r.URL.Path != "/jobs" || string(body) != `{"jobOrder":"job-1"}` {
			t.Errorf("request = %s %s %s", r.Method, r.URL.Path, body)
		}
		w.WriteHeader(status)
	}))
	defer machine.Close()

	s := New()
	s.address = func(string) string { return machine.URL }
	return s.Send(context.Background(), "mixer-1", "job-1")
}

func TestSend(t *testing.T) {
	if err := send(t, http.StatusAccepted); err != nil {
		t.Errorf("accepted: err = %v", err)
	}
	if err := send(t, http.StatusConflict); !errors.Is(err, ErrBusy) {
		t.Errorf("busy: err = %v, want ErrBusy", err)
	}
	// Anything else may pass, so it mustn't look like "busy".
	for _, status := range []int{http.StatusOK, http.StatusBadRequest, http.StatusInternalServerError} {
		if err := send(t, status); err == nil || errors.Is(err, ErrBusy) {
			t.Errorf("%d: err = %v", status, err)
		}
	}
}

func TestNoAnswer(t *testing.T) {
	machine := httptest.NewServer(http.NotFoundHandler())
	machine.Close()

	s := New()
	s.address = func(string) string { return machine.URL }
	if err := s.Send(context.Background(), "mixer-1", "job-1"); err == nil || errors.Is(err, ErrBusy) {
		t.Errorf("err = %v", err)
	}
}

func TestRedirectNotFollowed(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("followed the redirect: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer other.Close()
	machine := httptest.NewServer(http.RedirectHandler(other.URL, http.StatusTemporaryRedirect))
	defer machine.Close()

	s := New()
	s.address = func(string) string { return machine.URL }
	if err := s.Send(context.Background(), "mixer-1", "job-1"); err == nil || errors.Is(err, ErrBusy) {
		t.Errorf("err = %v", err)
	}
}

func TestAddress(t *testing.T) {
	if got := New().address("mixer-1"); got != "http://mixer-1:8080" {
		t.Errorf("address = %q", got)
	}
}
