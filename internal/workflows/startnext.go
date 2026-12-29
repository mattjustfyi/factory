package workflows

import (
	"cmp"
	"context"
	_ "embed"
	"fmt"
	"slices"

	"github.com/mattjustfyi/factory/internal/graph"
)

//go:embed next.graphql
var nextQuery string

//go:embed claim.graphql
var claimMutation string

//go:embed claimed.graphql
var claimedQuery string

//go:embed clear.graphql
var clearMutation string

// Job is a job order and the machine to send it to. The zero Job is none.
type Job struct {
	ID        string `json:"id,omitempty"`
	Equipment string `json:"equipment,omitempty"`
}

// The shape of the next job query's data, as Dgraph returns it.
type nextData struct {
	Machine *struct {
		EquipmentClass *reference `json:"equipmentClass"`
		Parent         *reference `json:"parent"`
	} `json:"machine"`
	Orders []openOrder `json:"orders"`
}

type openOrder struct {
	RequestState string  `json:"requestState"`
	WorkRequests []batch `json:"workRequests"`
}

type batch struct {
	ID        string    `json:"id"`
	JobOrders []openJob `json:"jobOrders"`
}

type openJob struct {
	ID             string `json:"id"`
	DispatchStatus string `json:"dispatchStatus"`
	WorkMaster     struct {
		ID             string    `json:"id"`
		EquipmentClass reference `json:"equipmentClass"`
	} `json:"workMaster"`
	Equipment *struct {
		ID     string     `json:"id"`
		Parent *reference `json:"parent"`
	} `json:"equipment"`
}

// Next finds the job a machine should be sent now, writing nothing. There's
// none if the machine already has a job that isn't completed, or if nothing in
// the current order is ready for it. The current order is the running one, or
// else the oldest waiting one.
func (s *Service) Next(ctx context.Context, equipment string) (Job, error) {
	var data nextData
	if err := s.graph.Do(ctx, nextQuery, map[string]any{"equipment": equipment}, &data); err != nil {
		return Job{}, fmt.Errorf("start next: read for %s: %w", equipment, err)
	}
	machine := data.Machine
	if machine == nil || machine.EquipmentClass == nil || machine.Parent == nil {
		return Job{}, nil
	}

	var current *openOrder
	for i, order := range data.Orders {
		for _, b := range order.WorkRequests {
			for _, j := range b.JobOrders {
				if j.Equipment != nil && j.Equipment.ID == equipment && j.DispatchStatus != "Completed" {
					return Job{}, nil
				}
			}
		}
		if current == nil || (order.RequestState == "Running" && current.RequestState != "Running") {
			current = &data.Orders[i]
		}
	}
	if current == nil {
		return Job{}, nil
	}

	// Batch order. Comparing lengths first puts batch 100 after batch 99.
	slices.SortFunc(current.WorkRequests, func(a, b batch) int {
		return cmp.Or(cmp.Compare(len(a.ID), len(b.ID)), cmp.Compare(a.ID, b.ID))
	})
	for _, b := range current.WorkRequests {
		for _, j := range b.JobOrders {
			if j.DispatchStatus != "Waiting" || j.Equipment != nil ||
				j.WorkMaster.EquipmentClass.ID != machine.EquipmentClass.ID {
				continue
			}
			if j.WorkMaster.ID == bakeWorkMaster && !b.mixedOn(machine.Parent.ID) {
				continue
			}
			return Job{ID: j.ID, Equipment: equipment}, nil
		}
	}
	return Job{}, nil
}

// mixedOn reports whether the batch's dough is ready on line.
func (b batch) mixedOn(line string) bool {
	return slices.ContainsFunc(b.JobOrders, func(j openJob) bool {
		return j.WorkMaster.ID == mixWorkMaster && j.DispatchStatus == "Completed" &&
			j.Equipment != nil && j.Equipment.Parent != nil && j.Equipment.Parent.ID == line
	})
}

// Claim sets a job's machine before the job is sent, so a job that's been sent
// but not yet reported as running isn't sent again. It reports false, with
// nothing changed, if another machine has the job or the job has gone. Claiming
// a job the machine already has is true: an earlier try got through, and its
// answer was lost.
func (s *Service) Claim(ctx context.Context, job Job) (bool, error) {
	var out struct {
		UpdateJobOrder struct {
			NumUids int `json:"numUids"`
		} `json:"updateJobOrder"`
	}
	vars := map[string]any{"jobOrder": job.ID, "equipment": job.Equipment, "note": graph.ChangeNote(ctx)}
	if err := s.graph.Do(ctx, claimMutation, vars, &out); err != nil {
		return false, fmt.Errorf("start next: claim %s: %w", job.ID, err)
	}
	if out.UpdateJobOrder.NumUids > 0 {
		return true, nil
	}

	var claimed struct {
		GetJobOrder *struct {
			Equipment *reference `json:"equipment"`
		} `json:"getJobOrder"`
	}
	if err := s.graph.Do(ctx, claimedQuery, map[string]any{"jobOrder": job.ID}, &claimed); err != nil {
		return false, fmt.Errorf("start next: claim %s: %w", job.ID, err)
	}
	got := claimed.GetJobOrder
	return got != nil && got.Equipment != nil && got.Equipment.ID == job.Equipment, nil
}

// Clear undoes Claim, for a job the machine didn't take.
func (s *Service) Clear(ctx context.Context, job Job) error {
	vars := map[string]any{"jobOrder": job.ID, "equipment": job.Equipment, "note": graph.ChangeNote(ctx)}
	if err := s.graph.Do(ctx, clearMutation, vars, nil); err != nil {
		return fmt.Errorf("start next: clear %s: %w", job.ID, err)
	}
	return nil
}
