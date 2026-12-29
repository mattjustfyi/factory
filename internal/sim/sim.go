// Package sim is a machine simulator. It takes "start job" requests over
// HTTP, reports the machine as running, waits, then reports it as done,
// publishing each change as a messages.Update.
package sim

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"sync"
	"time"

	"github.com/mattjustfyi/factory/internal/messages"
)

const (
	// maxBody caps a request body, so a bad caller can't fill the topic
	// with large messages.
	maxBody = 1 << 10

	// Publish attempts and the pause before the first retry (it doubles).
	defaultAttempts   = 4
	defaultRetryDelay = 500 * time.Millisecond
	publishTimeout    = 10 * time.Second
)

var jobOrderRE = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

// Publisher sends one update to the message log, returning once it has been
// confirmed.
type Publisher interface {
	Publish(ctx context.Context, u messages.Update) error
}

// Config sets up a Sim.
type Config struct {
	Equipment string        // equipment ID, also the message key
	JobTime   time.Duration // how long a job takes
	Publisher Publisher

	// Optional; zero means the defaults (4 attempts, 500ms).
	Attempts   int
	RetryDelay time.Duration
}

// Sim is one simulated machine.
type Sim struct {
	cfg Config

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu       sync.Mutex
	state    string
	job      string
	finished time.Time // when the latest job was done

	// For the factory floor's panel (panel.go).
	started      time.Time // when the latest job started
	jobsFinished int
	sent         []*Sent // the latest messages, oldest first
}

// New returns an idle machine.
func New(cfg Config) *Sim {
	if cfg.Attempts <= 0 {
		cfg.Attempts = defaultAttempts
	}
	if cfg.RetryDelay <= 0 {
		cfg.RetryDelay = defaultRetryDelay
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Sim{cfg: cfg, ctx: ctx, cancel: cancel, state: messages.StateIdle}
}

// Close abandons any job in progress, as a machine losing power would, and
// waits for its goroutine to finish.
func (s *Sim) Close() {
	s.cancel()
	s.wg.Wait()
}

// Status is the machine's current state.
type Status struct {
	Equipment string `json:"equipment"`
	State     string `json:"state"`
	JobOrder  string `json:"jobOrder,omitempty"`
	// Finished is when the job was done, set only while the state is done.
	Finished time.Time `json:"finished,omitzero"`
}

// Status returns the current state and job.
func (s *Sim) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	status := Status{Equipment: s.cfg.Equipment, State: s.state, JobOrder: s.job}
	if s.state == messages.StateDone {
		status.Finished = s.finished
	}
	return status
}

// ErrBusy is returned by Start while a job is running.
var ErrBusy = errors.New("sim: already running a job")

// Start accepts a job. The machine reports running now and done after the
// job time, and stays done until the next job.
//
// Sending the latest job again is accepted and starts nothing, so a caller
// that lost the answer can safely retry. The latest job is held in memory
// only, so a restarted machine would run it again.
func (s *Sim) Start(jobOrder string) error {
	s.mu.Lock()
	if jobOrder == s.job {
		s.mu.Unlock()
		return nil
	}
	if s.state == messages.StateRunning {
		s.mu.Unlock()
		return ErrBusy
	}
	s.state, s.job = messages.StateRunning, jobOrder
	started := time.Now()
	s.started = started
	s.mu.Unlock()

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.publish(started, messages.StateRunning, jobOrder)

		timer := time.NewTimer(s.cfg.JobTime - time.Since(started))
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-s.ctx.Done():
			return
		}

		finished := time.Now().UTC()
		s.mu.Lock()
		s.state, s.finished = messages.StateDone, finished
		s.jobsFinished++
		s.mu.Unlock()
		s.publish(finished, messages.StateDone, jobOrder)
	}()
	return nil
}

// publish sends one update, retrying a few times. If it still fails it logs
// and gives up: a real machine doesn't wait for the network, and its own
// state doesn't change because a message was lost.
func (s *Sim) publish(at time.Time, state, jobOrder string) {
	u := messages.Update{
		Equipment: s.cfg.Equipment,
		Time:      at.UTC(),
		Properties: map[string]string{
			messages.PropState:    state,
			messages.PropJobOrder: jobOrder,
		},
	}
	outcome := s.record(u)
	delay := s.cfg.RetryDelay
	for attempt := 1; ; attempt++ {
		ctx, cancel := context.WithTimeout(s.ctx, publishTimeout)
		err := s.cfg.Publisher.Publish(ctx, u)
		cancel()
		if err == nil {
			outcome(Confirmed)
			return
		}
		if attempt >= s.cfg.Attempts || s.ctx.Err() != nil {
			outcome(Lost)
			slog.Error("giving up publishing", "equipment", s.cfg.Equipment,
				"state", state, "jobOrder", jobOrder, "attempts", attempt, "err", err)
			return
		}
		slog.Warn("publish failed, retrying", "equipment", s.cfg.Equipment,
			"state", state, "attempt", attempt, "err", err)
		select {
		case <-time.After(delay):
			delay *= 2
		case <-s.ctx.Done():
			outcome(Lost)
			return
		}
	}
}

// Handler serves POST /jobs, GET /status and GET /healthz.
func (s *Sim) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.Status())
	})
	mux.HandleFunc("POST /jobs", s.handleStart)
	return mux
}

func (s *Sim) handleStart(w http.ResponseWriter, r *http.Request) {
	var req struct {
		JobOrder string `json:"jobOrder"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "body must be JSON like {\"jobOrder\": \"...\"}")
		return
	}
	if _, err := dec.Token(); err != io.EOF {
		writeError(w, http.StatusBadRequest, "body must be a single JSON object")
		return
	}
	if !jobOrderRE.MatchString(req.JobOrder) {
		writeError(w, http.StatusBadRequest, "jobOrder must be 1-128 characters: letters, digits, '-', '_' or '.'")
		return
	}
	if err := s.Start(req.JobOrder); err != nil {
		writeError(w, http.StatusConflict, "already running a job")
		return
	}
	writeJSON(w, http.StatusAccepted, s.Status())
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}
