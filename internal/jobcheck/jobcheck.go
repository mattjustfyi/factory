// Package jobcheck is an add-on to the data hub: it looks at a job that was
// sent to a machine and hasn't finished, asks the machine what it's doing, and
// marks what's wrong on the job. Nothing in it knows about Restate, which calls
// it.
package jobcheck

import (
	"context"
	_ "embed"
	"fmt"
	"log/slog"
	"time"

	"github.com/mattjustfyi/factory/internal/dispatch"
	"github.com/mattjustfyi/factory/internal/messages"
)

//go:embed read.graphql
var readQuery string

//go:embed mark.graphql
var markMutation string

// Problem is what's wrong with a job, as the graph's JobProblem has it.
type Problem string

const (
	Late          Problem = "Late"
	Stuck         Problem = "Stuck"
	NotResponding Problem = "NotResponding"
)

// Querier runs a GraphQL query or mutation. *graph.Client is one.
type Querier interface {
	Do(ctx context.Context, query string, vars map[string]any, out any) error
}

// Machines asks a machine what it's doing. *dispatch.Sender is one.
type Machines interface {
	Status(ctx context.Context, machine string) (dispatch.Status, error)
}

// Service checks jobs.
type Service struct {
	graph    Querier
	machines Machines
}

// New returns a Service that reads and marks jobs in g.
func New(g Querier, m Machines) *Service { return &Service{graph: g, machines: m} }

// Finding is what one look at a job found. The zero Finding means there's
// nothing left to check.
type Finding struct {
	Problem Problem `json:"problem,omitempty"`
	// Done is the machine's "done" message, if it says it has finished a job
	// the graph still has as unfinished.
	Done *messages.Update `json:"done,omitempty"`
}

// machineFor returns the machine that has the job, or nothing if the job is
// completed, gone or on no machine.
func (s *Service) machineFor(ctx context.Context, job string) (string, error) {
	var data struct {
		Job *struct {
			DispatchStatus string `json:"dispatchStatus"`
			Equipment      *struct {
				ID string `json:"id"`
			} `json:"equipment"`
		} `json:"getJobOrder"`
	}
	if err := s.graph.Do(ctx, readQuery, map[string]any{"jobOrder": job}, &data); err != nil {
		return "", fmt.Errorf("check job: read %s: %w", job, err)
	}
	if data.Job == nil || data.Job.DispatchStatus == "Completed" || data.Job.Equipment == nil {
		return "", nil
	}
	return data.Job.Equipment.ID, nil
}

// Look finds what's wrong with a job, writing nothing. A machine that doesn't
// answer is a finding, not an error.
func (s *Service) Look(ctx context.Context, job string) (Finding, error) {
	machine, err := s.machineFor(ctx, job)
	if err != nil || machine == "" {
		return Finding{}, err
	}
	status, noAnswer := s.machines.Status(ctx, machine)

	// The job may have finished, or been taken off the machine, while the
	// machine was being asked.
	now, err := s.machineFor(ctx, job)
	if err != nil || now != machine {
		return Finding{}, err
	}

	switch {
	case noAnswer != nil:
		slog.Warn("no answer from machine", "equipment", machine, "jobOrder", job, "err", noAnswer)
		return Finding{Problem: NotResponding}, nil
	case status.JobOrder == job && status.State == messages.StateRunning:
		return Finding{Problem: Late}, nil
	case status.JobOrder == job && status.State == messages.StateDone:
		at := status.Finished
		if at.IsZero() {
			at = time.Now().UTC()
		}
		return Finding{Problem: Late, Done: &messages.Update{
			Equipment: machine,
			Time:      at,
			Properties: map[string]string{
				messages.PropState:    messages.StateDone,
				messages.PropJobOrder: job,
			},
		}}, nil
	}
	return Finding{Problem: Stuck}, nil
}

// Mark puts a problem on a job, unless the job has finished or left its machine
// since it was looked at. Doing it twice is harmless.
func (s *Service) Mark(ctx context.Context, job string, problem Problem) error {
	vars := map[string]any{"jobOrder": job, "problem": problem}
	if err := s.graph.Do(ctx, markMutation, vars, nil); err != nil {
		return fmt.Errorf("check job: mark %s: %w", job, err)
	}
	return nil
}
