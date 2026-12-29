package workflows

import (
	"cmp"
	"context"
	_ "embed"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/mattjustfyi/factory/internal/graph"
	"github.com/mattjustfyi/factory/internal/isa95"
)

//go:embed job.graphql
var jobQuery string

//go:embed running.graphql
var runningMutation string

//go:embed completed.graphql
var completedMutation string

//go:embed lots.graphql
var lotsMutation string

//go:embed response.graphql
var responseMutation string

// Why a machine's report about a job records nothing.
const (
	skipUnknown  = "job not in the graph"
	skipMismatch = "job is for another type of machine"
	skipRecorded = "job already recorded"
)

// The shape of the job query's data, as Dgraph returns it.
type jobData struct {
	Machine *struct {
		EquipmentClass *reference `json:"equipmentClass"`
		Parent         *struct {
			Children []struct {
				ID             string     `json:"id"`
				EquipmentClass *reference `json:"equipmentClass"`
			} `json:"children"`
		} `json:"parent"`
	} `json:"machine"`
	Bake *struct {
		EquipmentClass reference `json:"equipmentClass"`
	} `json:"bake"`
	Job *struct {
		DispatchStatus string `json:"dispatchStatus"`
		Quantity       int    `json:"quantity"`
		JobResponse    *struct {
			StartTime time.Time `json:"startTime"`
		} `json:"jobResponse"`
		WorkRequest struct {
			ID                string    `json:"id"`
			OperationsRequest reference `json:"operationsRequest"`
		} `json:"workRequest"`
		WorkMaster struct {
			EquipmentClass         reference  `json:"equipmentClass"`
			MaterialSpecifications []material `json:"materialSpecifications"`
		} `json:"workMaster"`
	} `json:"job"`
}

// material is one of a work master's material specifications, with the lots of
// that material still available.
type material struct {
	MaterialUse        string  `json:"materialUse"`
	Quantity           float64 `json:"quantity"`
	UnitOfMeasure      string  `json:"unitOfMeasure"`
	MaterialDefinition struct {
		ID   string `json:"id"`
		Lots []Lot  `json:"lots"`
	} `json:"materialDefinition"`
}

func (s *Service) readJob(ctx context.Context, e isa95.Event) (jobData, error) {
	var data jobData
	vars := map[string]any{"equipment": e.Equipment, "jobOrder": e.JobOrder, "bake": bakeWorkMaster}
	if err := s.graph.Do(ctx, jobQuery, vars, &data); err != nil {
		return jobData{}, fmt.Errorf("read job %s: %w", e.JobOrder, err)
	}
	return data, nil
}

// skip says why the job can't be this machine's, or nothing if it can. A job
// started by hand may be one the graph has never heard of.
func (d jobData) skip() string {
	switch {
	case d.Job == nil:
		return skipUnknown
	case d.Machine == nil || d.Machine.EquipmentClass == nil ||
		d.Machine.EquipmentClass.ID != d.Job.WorkMaster.EquipmentClass.ID:
		return skipMismatch
	}
	return ""
}

// oven is the oven on the machine's line, or nothing if there isn't one.
func (d jobData) oven() string {
	if d.Machine == nil || d.Machine.Parent == nil || d.Bake == nil {
		return ""
	}
	for _, m := range d.Machine.Parent.Children {
		if m.EquipmentClass != nil && m.EquipmentClass.ID == d.Bake.EquipmentClass.ID {
			return m.ID
		}
	}
	return ""
}

// jobVars are the variables for the two mutations that move a job on.
func jobVars(ctx context.Context, e isa95.Event, order string) map[string]any {
	return map[string]any{"equipment": e.Equipment, "jobOrder": e.JobOrder, "order": order, "note": graph.ChangeNote(ctx)}
}

func responseID(job string) string { return job + "-response" }

// writeResponse creates or adds to a job's response. at is the machine's time
// for field, and is left out if it has none.
func (s *Service) writeResponse(ctx context.Context, e isa95.Event, field string, actuals []Actual) error {
	response := map[string]any{
		"id":         responseID(e.JobOrder),
		"jobOrder":   map[string]any{"id": e.JobOrder},
		"equipment":  map[string]any{"id": e.Equipment},
		"changeNote": graph.ChangeNote(ctx),
	}
	if !e.Time.IsZero() {
		response[field] = e.Time.UTC().Format(time.RFC3339Nano)
	}
	var inputs []map[string]any
	for _, a := range actuals {
		inputs = append(inputs, map[string]any{
			"id":            responseID(e.JobOrder) + "-" + a.Lot,
			"materialLot":   map[string]any{"id": a.Lot},
			"materialUse":   a.Use,
			"quantity":      a.Quantity,
			"unitOfMeasure": a.Unit,
		})
	}
	if inputs != nil {
		response["materialActuals"] = inputs
	}
	if err := s.graph.Do(ctx, responseMutation, map[string]any{"response": response}, nil); err != nil {
		return fmt.Errorf("write response for %s: %w", e.JobOrder, err)
	}
	return nil
}

// Running records that a machine has started a job: its start time, and the job
// and order as running. It returns why if it recorded nothing.
func (s *Service) Running(ctx context.Context, e isa95.Event) (string, error) {
	data, err := s.readJob(ctx, e)
	if err != nil {
		return "", err
	}
	if skip := data.skip(); skip != "" {
		return skip, nil
	}
	if err := s.writeResponse(ctx, e, "startTime", nil); err != nil {
		return "", err
	}
	order := data.Job.WorkRequest.OperationsRequest.ID
	if err := s.graph.Do(ctx, runningMutation, jobVars(ctx, e, order), nil); err != nil {
		return "", fmt.Errorf("mark %s running: %w", e.JobOrder, err)
	}
	return "", nil
}

// Lot is one material lot.
type Lot struct {
	ID            string  `json:"id"`
	Material      string  `json:"material,omitempty"`
	Quantity      float64 `json:"quantity"`
	UnitOfMeasure string  `json:"unitOfMeasure"`
}

// Actual is how much of a lot a job used or made.
type Actual struct {
	Lot      string  `json:"lot"`
	Use      string  `json:"use"`
	Quantity float64 `json:"quantity"`
	Unit     string  `json:"unit"`
}

// Finished is what a done job did, worked out before anything is written.
type Finished struct {
	// Oven is the oven on the machine's line, which may now have work.
	Oven string `json:"oven,omitempty"`
	// Skip is why there's nothing to write, if there isn't.
	Skip  string `json:"skip,omitempty"`
	Order string `json:"order,omitempty"`
	// Started is when the machine said it started the job, if it did.
	Started time.Time `json:"started,omitzero"`
	// Lots are the lots to write: what's left in each one used, and the one
	// made.
	Lots    []Lot    `json:"lots,omitempty"`
	Actuals []Actual `json:"actuals,omitempty"`
	// Shortages are materials there wasn't enough of. The job is done anyway,
	// so it used what there was.
	Shortages []Shortage `json:"shortages,omitempty"`
}

// ReadFinished works out what a done job used and made, writing nothing. It
// uses the recipe's amounts (backflush), from the batch's own lot if it has one
// and then the lowest lot ID. Lots are named for the batch, such as
// ...-batch-01-dough.
func (s *Service) ReadFinished(ctx context.Context, e isa95.Event) (Finished, error) {
	data, err := s.readJob(ctx, e)
	if err != nil {
		return Finished{}, err
	}
	done := Finished{Oven: data.oven(), Skip: data.skip()}
	if done.Skip == "" && data.Job.DispatchStatus == "Completed" {
		done.Skip = skipRecorded
	}
	if done.Skip != "" {
		return done, nil
	}
	job := data.Job
	done.Order = job.WorkRequest.OperationsRequest.ID
	if job.JobResponse != nil {
		done.Started = job.JobResponse.StartTime
	}

	for _, m := range job.WorkMaster.MaterialSpecifications {
		id := m.MaterialDefinition.ID
		own := job.WorkRequest.ID + "-" + id
		amount := round(m.Quantity * float64(job.Quantity))
		switch m.MaterialUse {
		case "Produced":
			done.Lots = append(done.Lots, Lot{ID: own, Material: id, Quantity: amount, UnitOfMeasure: m.UnitOfMeasure})
			done.Actuals = append(done.Actuals, Actual{own, m.MaterialUse, amount, m.UnitOfMeasure})
		case "Consumed":
			// Comparing lengths first puts lot 10000 after lot 9999.
			lots := m.MaterialDefinition.Lots
			slices.SortFunc(lots, func(a, b Lot) int {
				return cmp.Or(cmp.Compare(btoi(a.ID != own), btoi(b.ID != own)),
					cmp.Compare(len(a.ID), len(b.ID)), cmp.Compare(a.ID, b.ID))
			})
			left := amount
			for _, lot := range lots {
				take := min(lot.Quantity, left)
				if take <= 0 {
					continue
				}
				left = round(left - take)
				lot.Material, lot.Quantity = id, round(lot.Quantity-take)
				done.Lots = append(done.Lots, lot)
				done.Actuals = append(done.Actuals, Actual{lot.ID, m.MaterialUse, take, m.UnitOfMeasure})
			}
			if left > 0 {
				done.Shortages = append(done.Shortages, Shortage{id, amount, round(amount - left)})
			}
		}
	}
	return done, nil
}

// round drops the tiny leftovers of adding decimals in binary, so that a used
// up lot comes to exactly zero.
func round(amount float64) float64 { return math.Round(amount*1e6) / 1e6 }

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// WriteLots takes what the job used off its lots and adds the lot it made. A
// lot with nothing left is Consumed.
func (s *Service) WriteLots(ctx context.Context, f Finished) error {
	if len(f.Lots) == 0 {
		return nil
	}
	input := make([]map[string]any, len(f.Lots))
	for i, lot := range f.Lots {
		status := "Available"
		if lot.Quantity <= 0 {
			status = "Consumed"
		}
		input[i] = map[string]any{
			"id":                 lot.ID,
			"materialDefinition": map[string]any{"id": lot.Material},
			"quantity":           lot.Quantity,
			"unitOfMeasure":      lot.UnitOfMeasure,
			"status":             status,
		}
	}
	// The lots are saved together, so one note covers them all.
	input[0]["changeNote"] = graph.ChangeNote(ctx)
	if err := s.graph.Do(ctx, lotsMutation, map[string]any{"lots": input}, nil); err != nil {
		return fmt.Errorf("write lots: %w", err)
	}
	return nil
}

// WriteResponse records the job's end time and the lots it used and made.
func (s *Service) WriteResponse(ctx context.Context, e isa95.Event, f Finished) error {
	return s.writeResponse(ctx, e, "endTime", f.Actuals)
}

// MarkCompleted is the last write for a done job: until it's made, a repeat of
// the machine's message records the job again.
func (s *Service) MarkCompleted(ctx context.Context, e isa95.Event, f Finished) error {
	if err := s.graph.Do(ctx, completedMutation, jobVars(ctx, e, f.Order), nil); err != nil {
		return fmt.Errorf("mark %s completed: %w", e.JobOrder, err)
	}
	return nil
}
