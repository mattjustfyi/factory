package workflows

import (
	"context"
	_ "embed"
	"fmt"
	"slices"

	"github.com/mattjustfyi/factory/internal/graph"
)

//go:embed order.graphql
var completionQuery string

//go:embed ordercompleted.graphql
var orderCompletedMutation string

// Why an order isn't completed.
const (
	skipNoOrder   = "order not in the graph"
	skipCompleted = "order already completed"
	skipHeld      = "order is held"
	skipBatches   = "batches still to finish"
)

// Completion is whether an order can be completed.
type Completion struct {
	// Skip is why it can't, if it can't.
	Skip string `json:"skip,omitempty"`
	// Label is the order's name, such as "1,000 loaves".
	Label string `json:"label,omitempty"`
	// Mixers are the machines that mixed it, which are free to start the next
	// order.
	Mixers []string `json:"mixers,omitempty"`
}

// The shape of the completion query's data, as Dgraph returns it.
type completionData struct {
	Order *struct {
		Label        string  `json:"label"`
		RequestState string  `json:"requestState"`
		WorkRequests []batch `json:"workRequests"`
	} `json:"order"`
}

// ReadCompletion checks whether every one of the order's jobs is completed,
// writing nothing.
func (s *Service) ReadCompletion(ctx context.Context, id string) (Completion, error) {
	var data completionData
	if err := s.graph.Do(ctx, completionQuery, map[string]any{"order": id}, &data); err != nil {
		return Completion{}, fmt.Errorf("complete order: read %s: %w", id, err)
	}
	order := data.Order
	switch {
	case order == nil:
		return Completion{Skip: skipNoOrder}, nil
	case order.RequestState == "Completed":
		return Completion{Skip: skipCompleted}, nil
	case order.RequestState == "Held":
		return Completion{Skip: skipHeld}, nil
	}

	done := Completion{Label: order.Label}
	for _, b := range order.WorkRequests {
		for _, j := range b.JobOrders {
			if j.DispatchStatus != "Completed" {
				return Completion{Skip: skipBatches}, nil
			}
			if j.WorkMaster.ID == mixWorkMaster && j.Equipment != nil &&
				!slices.Contains(done.Mixers, j.Equipment.ID) {
				done.Mixers = append(done.Mixers, j.Equipment.ID)
			}
		}
	}
	return done, nil
}

// CompleteOrder marks the order completed. Doing it twice is harmless.
func (s *Service) CompleteOrder(ctx context.Context, id string) error {
	if err := s.graph.Do(ctx, orderCompletedMutation, map[string]any{"order": id, "note": graph.ChangeNote(ctx)}, nil); err != nil {
		return fmt.Errorf("complete order %s: %w", id, err)
	}
	return nil
}
