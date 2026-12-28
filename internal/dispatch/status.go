package dispatch

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"go.opentelemetry.io/otel/attribute"

	"github.com/mattjustfyi/factory/internal/telemetry"
)

const (
	// statusTimeout is how long a machine has to say what it's doing.
	statusTimeout = 5 * time.Second
	// maxStatus caps how much of an answer is read.
	maxStatus = 1 << 10
)

// Status is what a machine says it's doing.
type Status struct {
	State    string `json:"state"`
	JobOrder string `json:"jobOrder"`
	// Finished is when the job was done, if the state is done.
	Finished time.Time `json:"finished"`
}

// Status asks machine what it's doing. An error means there was no answer, so
// nothing is known about the machine.
func (s *Sender) Status(ctx context.Context, machine string) (_ Status, err error) {
	ctx, end := telemetry.Start(ctx, "ask status of "+machine, attribute.String("factory.equipment", machine))
	defer func() { end(err) }()
	ctx, cancel := context.WithTimeout(ctx, statusTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.address(machine)+"/status", nil)
	if err != nil {
		return Status{}, fmt.Errorf("dispatch: %w", err)
	}
	resp, err := s.http.Do(req)
	if err != nil {
		return Status{}, fmt.Errorf("dispatch: status of %s: %w", machine, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Status{}, fmt.Errorf("dispatch: status of %s: %s", machine, resp.Status)
	}
	var status Status
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxStatus)).Decode(&status); err != nil {
		return Status{}, fmt.Errorf("dispatch: status of %s: %w", machine, err)
	}
	if status.State == "" {
		return Status{}, fmt.Errorf("dispatch: status of %s: no state", machine)
	}
	return status, nil
}
