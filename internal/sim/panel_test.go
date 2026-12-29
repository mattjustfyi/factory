package sim

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mattjustfyi/factory/internal/messages"
)

func panel(t *testing.T, s *Sim) PanelStatus {
	t.Helper()
	rec := httptest.NewRecorder()
	s.PanelHandler().ServeHTTP(rec, httptest.NewRequest("GET", "/status", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /status: %d", rec.Code)
	}
	var p PanelStatus
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
		t.Fatal(err)
	}
	return p
}

// waitFor reads the panel until it's as wanted, as the outcome of a message is
// noted just after Redpanda answers.
func waitFor(t *testing.T, s *Sim, ok func(PanelStatus) bool) PanelStatus {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(time.Millisecond) {
		p := panel(t, s)
		if ok(p) {
			return p
		}
		if time.Now().After(deadline) {
			t.Fatalf("panel is still %+v", p)
		}
	}
}

// The panel's port is for looking: nothing on it can start a job.
func TestPanelCannotStartAJob(t *testing.T) {
	s := newSim(t, newFake(0), time.Minute)
	for _, method := range []string{"POST", "PUT", "GET"} {
		rec := httptest.NewRecorder()
		s.PanelHandler().ServeHTTP(rec, httptest.NewRequest(method, "/jobs", strings.NewReader(`{"jobOrder":"job-1"}`)))
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s /jobs: %d, want 404", method, rec.Code)
		}
	}
	if got := s.Status().State; got != messages.StateIdle {
		t.Errorf("state %q, want idle", got)
	}
}

func TestPanel(t *testing.T) {
	s := newSim(t, newFake(0), 30*time.Millisecond)
	if p := panel(t, s); p.State != messages.StateIdle || p.JobsFinished != 0 || len(p.Messages) != 0 || p.JobSeconds != 0.03 {
		t.Errorf("before any job: %+v", p)
	}

	for n, job := range []string{"job-1", "job-2", "job-3"} {
		if err := s.Start(job); err != nil {
			t.Fatal(err)
		}
		waitFor(t, s, func(p PanelStatus) bool {
			return p.JobsFinished == n+1 && p.Messages[0].Outcome == Confirmed
		})
	}

	p := panel(t, s)
	if p.State != messages.StateDone || p.JobOrder != "job-3" || len(p.Messages) != keptMessages {
		t.Fatalf("after 3 jobs: %+v", p)
	}
	newest := p.Messages[0].Message
	if newest.Properties[messages.PropState] != messages.StateDone || newest.Properties[messages.PropJobOrder] != "job-3" {
		t.Errorf("newest message %+v", newest)
	}
}

func TestPanelWhileRunning(t *testing.T) {
	s := newSim(t, newFake(0), time.Minute)
	if err := s.Start("job-1"); err != nil {
		t.Fatal(err)
	}
	p := waitFor(t, s, func(p PanelStatus) bool { return len(p.Messages) == 1 && p.Elapsed > 0 })
	if p.State != messages.StateRunning || p.Elapsed > p.JobSeconds || p.JobsFinished != 0 {
		t.Errorf("running: %+v", p)
	}
}

func TestPanelShowsALostMessage(t *testing.T) {
	s := newSim(t, newFake(100), time.Minute)
	if err := s.Start("job-1"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, s, func(p PanelStatus) bool { return len(p.Messages) == 1 && p.Messages[0].Outcome == Lost })
}
