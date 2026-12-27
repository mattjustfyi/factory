package sim

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mattjustfyi/factory/internal/messages"
)

// fakePublisher records updates; its first `failures` calls return an error.
type fakePublisher struct {
	mu       sync.Mutex
	failures int
	calls    int
	got      chan messages.Update
}

func newFake(failures int) *fakePublisher {
	return &fakePublisher{failures: failures, got: make(chan messages.Update, 16)}
}

func (f *fakePublisher) Publish(ctx context.Context, u messages.Update) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.failures > 0 {
		f.failures--
		return errors.New("broker down")
	}
	f.got <- u
	return nil
}

func (f *fakePublisher) attempts() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func (f *fakePublisher) next(t *testing.T) messages.Update {
	t.Helper()
	select {
	case u := <-f.got:
		return u
	case <-time.After(2 * time.Second):
		t.Fatal("no update published")
		return messages.Update{}
	}
}

func newSim(t *testing.T, pub Publisher, jobTime time.Duration) *Sim {
	t.Helper()
	s := New(Config{Equipment: "mixer-1", JobTime: jobTime, Publisher: pub, Attempts: 3, RetryDelay: time.Millisecond})
	t.Cleanup(s.Close)
	return s
}

func post(s *Sim, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/jobs", strings.NewReader(body)))
	return rec
}

func TestJobRunsThenDone(t *testing.T) {
	pub := newFake(0)
	s := newSim(t, pub, 50*time.Millisecond)

	if got := s.Status().State; got != messages.StateIdle {
		t.Fatalf("starts %q", got)
	}
	if rec := post(s, `{"jobOrder":"order-1-batch-03-mix"}`); rec.Code != http.StatusAccepted {
		t.Fatalf("got %d: %s", rec.Code, rec.Body)
	}

	run := pub.next(t)
	if run.Equipment != "mixer-1" || string(run.Key()) != "mixer-1" ||
		run.Properties[messages.PropState] != messages.StateRunning ||
		run.Properties[messages.PropJobOrder] != "order-1-batch-03-mix" {
		t.Errorf("running update %+v", run)
	}
	done := pub.next(t)
	if done.Properties[messages.PropState] != messages.StateDone ||
		done.Properties[messages.PropJobOrder] != "order-1-batch-03-mix" {
		t.Errorf("done update %+v", done)
	}
	if d := done.Time.Sub(run.Time); d < 40*time.Millisecond {
		t.Errorf("done only %v after running", d)
	}
	if got := s.Status(); got.State != messages.StateDone || got.JobOrder != "order-1-batch-03-mix" {
		t.Errorf("stays done with its job: %+v", got)
	}
	// The status gives the same finish time as the message did.
	if got := s.Status().Finished; !got.Equal(done.Time) {
		t.Errorf("finished = %v, want %v", got, done.Time)
	}

	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/status", nil))
	if !strings.Contains(rec.Body.String(), `"finished":"`) {
		t.Errorf("status when done: %s", rec.Body)
	}

	// Done accepts the next job.
	if rec := post(s, `{"jobOrder":"next"}`); rec.Code != http.StatusAccepted {
		t.Errorf("second job got %d", rec.Code)
	}
}

func TestBusyGets409(t *testing.T) {
	pub := newFake(0)
	s := newSim(t, pub, time.Hour)
	if rec := post(s, `{"jobOrder":"a"}`); rec.Code != http.StatusAccepted {
		t.Fatalf("got %d", rec.Code)
	}
	rec := post(s, `{"jobOrder":"b"}`)
	if rec.Code != http.StatusConflict {
		t.Errorf("got %d", rec.Code)
	}
	if got := s.Status().JobOrder; got != "a" {
		t.Errorf("job replaced by %q", got)
	}
	pub.next(t) // only the first job's running update
	select {
	case u := <-pub.got:
		t.Errorf("extra update %+v", u)
	case <-time.After(20 * time.Millisecond):
	}
}

func TestRepeatedJobRunsOnce(t *testing.T) {
	pub := newFake(0)
	s := newSim(t, pub, 50*time.Millisecond)

	// Sent three times: while running twice, then once it's done.
	for range 2 {
		if rec := post(s, `{"jobOrder":"a"}`); rec.Code != http.StatusAccepted {
			t.Fatalf("while running got %d: %s", rec.Code, rec.Body)
		}
	}
	pub.next(t) // running
	pub.next(t) // done
	if rec := post(s, `{"jobOrder":"a"}`); rec.Code != http.StatusAccepted {
		t.Fatalf("once done got %d: %s", rec.Code, rec.Body)
	}

	if got := s.Status(); got.State != messages.StateDone || got.JobOrder != "a" {
		t.Errorf("started again: %+v", got)
	}
	select {
	case u := <-pub.got:
		t.Errorf("extra update %+v", u)
	case <-time.After(100 * time.Millisecond): // longer than a job
	}
}

func TestBadRequests(t *testing.T) {
	cases := map[string]string{
		"not json":      `nope`,
		"empty":         ``,
		"unknown field": `{"jobOrder":"a","x":1}`,
		"missing job":   `{}`,
		"empty job":     `{"jobOrder":""}`,
		"bad chars":     `{"jobOrder":"a b"}`,
		"slash":         `{"jobOrder":"a/b"}`,
		"too long":      `{"jobOrder":"` + strings.Repeat("a", 129) + `"}`,
		"huge body":     `{"jobOrder":"a","pad":"` + strings.Repeat("x", 2000) + `"}`,
		"two objects":   `{"jobOrder":"a"}{"jobOrder":"b"}`,
		"wrong type":    `{"jobOrder":5}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			pub := newFake(0)
			s := newSim(t, pub, time.Hour)
			if rec := post(s, body); rec.Code != http.StatusBadRequest {
				t.Errorf("got %d", rec.Code)
			}
			if s.Status().State != messages.StateIdle || pub.attempts() != 0 {
				t.Errorf("a refused request changed things: %+v, %d publishes", s.Status(), pub.attempts())
			}
		})
	}
}

func TestLongestAllowedJobOrder(t *testing.T) {
	s := newSim(t, newFake(0), time.Hour)
	if rec := post(s, `{"jobOrder":"`+strings.Repeat("a.B_-9", 21)+`ab"}`); rec.Code != http.StatusAccepted {
		t.Errorf("128 characters got %d", rec.Code)
	}
}

func TestPublishRetries(t *testing.T) {
	pub := newFake(2) // fails twice, then works
	s := newSim(t, pub, time.Hour)
	post(s, `{"jobOrder":"a"}`)
	if u := pub.next(t); u.Properties[messages.PropState] != messages.StateRunning {
		t.Errorf("got %+v", u)
	}
	if n := pub.attempts(); n != 3 {
		t.Errorf("%d attempts", n)
	}
}

func TestPublishGivesUpButMachineKeepsGoing(t *testing.T) {
	pub := newFake(1000)
	s := newSim(t, pub, 20*time.Millisecond)
	post(s, `{"jobOrder":"a"}`)
	// 3 attempts for running, then 3 for done.
	deadline := time.Now().Add(2 * time.Second)
	for s.Status().State != messages.StateDone || pub.attempts() < 6 {
		if time.Now().After(deadline) {
			t.Fatalf("state %q after %d attempts", s.Status().State, pub.attempts())
		}
		time.Sleep(5 * time.Millisecond)
	}
	s.Close()
	if n := pub.attempts(); n != 6 {
		t.Errorf("%d attempts", n)
	}
}

func TestCloseAbandonsJob(t *testing.T) {
	pub := newFake(0)
	s := newSim(t, pub, time.Hour)
	post(s, `{"jobOrder":"a"}`)
	pub.next(t)
	s.Close() // returns only once the job goroutine has stopped
	if got := s.Status().State; got != messages.StateRunning {
		t.Errorf("state %q", got)
	}
}

func TestStatusAndHealthz(t *testing.T) {
	s := newSim(t, newFake(0), time.Hour)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/status", nil))
	if rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != `{"equipment":"mixer-1","state":"idle"}` {
		t.Errorf("status %d %s", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/healthz", nil))
	if rec.Code != 200 {
		t.Errorf("healthz %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/jobs", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET /jobs got %d", rec.Code)
	}
}
