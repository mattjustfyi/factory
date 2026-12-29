package sim

import (
	"net/http"
	"slices"
	"time"

	"github.com/mattjustfyi/factory/internal/messages"
)

// keptMessages is how many of the latest messages a machine remembers.
const keptMessages = 4

// What became of a message the machine sent.
const (
	Sending   = "sending"   // waiting for Redpanda to confirm it
	Confirmed = "confirmed" // Redpanda has it
	Lost      = "lost"      // the machine gave up, so Redpanda may not have it
)

// Sent is one message the machine published, as sent.
type Sent struct {
	Message messages.Update `json:"message"`
	Outcome string          `json:"outcome"`
}

// PanelStatus is everything the machine knows about itself, for the factory
// floor's page. That page is public, so a message here carries only what the
// one on Redpanda does.
type PanelStatus struct {
	Equipment string `json:"equipment"`
	State     string `json:"state"`
	JobOrder  string `json:"jobOrder,omitempty"`
	// Elapsed is how long ago a running job started, by the machine's own
	// clock, and JobSeconds is how long a job takes.
	Elapsed    float64 `json:"elapsedSeconds"`
	JobSeconds float64 `json:"jobSeconds"`
	// JobsFinished counts from when the machine was switched on.
	JobsFinished int    `json:"jobsFinished"`
	Messages     []Sent `json:"messages"` // newest first
}

// Panel returns the status with what the panel shows as well. It's a separate
// answer from Status, which the hub reads and keeps small.
func (s *Sim) Panel() PanelStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := PanelStatus{
		Equipment:    s.cfg.Equipment,
		State:        s.state,
		JobOrder:     s.job,
		JobSeconds:   s.cfg.JobTime.Seconds(),
		JobsFinished: s.jobsFinished,
		Messages:     []Sent{},
	}
	if s.state == messages.StateRunning {
		p.Elapsed = min(time.Since(s.started).Seconds(), p.JobSeconds)
	}
	for _, m := range slices.Backward(s.sent) {
		p.Messages = append(p.Messages, *m)
	}
	return p
}

// PanelHandler serves GET /status for the factory floor, on its own port. It
// has no route that starts a job, so whoever can reach it can only look.
func (s *Sim) PanelHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.Panel())
	})
	return mux
}

// record keeps a message that's about to be sent, and returns a function that
// notes what became of it.
func (s *Sim) record(u messages.Update) func(outcome string) {
	m := &Sent{Message: u, Outcome: Sending}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sent = append(s.sent, m)
	if len(s.sent) > keptMessages {
		s.sent = slices.Delete(s.sent, 0, len(s.sent)-keptMessages)
	}
	return func(outcome string) {
		s.mu.Lock()
		defer s.mu.Unlock()
		m.Outcome = outcome
	}
}
