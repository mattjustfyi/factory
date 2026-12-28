// Package dispatch sends a job to a machine, and asks a machine what it's
// doing. Both go through here, so that how the hub reaches a machine can change
// in one place.
package dispatch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"go.opentelemetry.io/otel/attribute"

	"github.com/mattjustfyi/factory/internal/telemetry"
)

// ErrBusy means the machine is running another job, so it didn't take this one.
var ErrBusy = errors.New("dispatch: machine busy")

// Sender sends jobs to machines over HTTP.
type Sender struct {
	// address gives a machine's base URL.
	address func(machine string) string
	http    *http.Client
}

// New returns a Sender that finds each machine by its ID, which is also its
// Kubernetes Service name: mixer-1 is at http://mixer-1:8080.
func New() *Sender {
	return &Sender{
		address: func(machine string) string { return "http://" + machine + ":8080" },
		http: &http.Client{
			Timeout: 10 * time.Second,
			// A redirect is a failed send: a machine mustn't be able to
			// point the hub at another address.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

// Send asks machine to run jobOrder, returning nil once the machine has taken
// it. A machine accepts its latest job again without running it twice, so a
// send whose answer was lost can be tried again.
//
// ErrBusy means the machine is running something else. After any other error
// it isn't known whether the machine took the job.
func (s *Sender) Send(ctx context.Context, machine, jobOrder string) (err error) {
	ctx, end := telemetry.Start(ctx, "send job to "+machine, attribute.String("factory.equipment", machine))
	defer func() {
		// Busy is an answer, not a failure.
		if errors.Is(err, ErrBusy) {
			end(nil)
			return
		}
		end(err)
	}()

	body, err := json.Marshal(struct {
		JobOrder string `json:"jobOrder"`
	}{jobOrder})
	if err != nil {
		return fmt.Errorf("dispatch: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.address(machine)+"/jobs", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("dispatch: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := s.http.Do(req)
	if err != nil {
		return fmt.Errorf("dispatch: send %s to %s: %w", jobOrder, machine, err)
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusAccepted:
		return nil
	case http.StatusConflict:
		return ErrBusy
	}
	return fmt.Errorf("dispatch: send %s to %s: %s", jobOrder, machine, resp.Status)
}
