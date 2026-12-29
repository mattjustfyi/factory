// Package isa95 is the mini ISA-95 service: it takes a machine's update,
// checks it against the factory in the graph, sets the machine's readings and
// says which rule the update sets off. Only the rule table is specific to a
// type of machine.
//
// Reading and writing are separate calls, so the caller can record each one:
// a write that is tried again still knows the values from before it.
package isa95

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"

	"github.com/mattjustfyi/factory/internal/graph"
	"github.com/mattjustfyi/factory/internal/messages"
)

//go:embed read.graphql
var readQuery string

//go:embed write.graphql
var writeMutation string

// ErrBadUpdate marks an update that can never be recorded, however often it
// is tried. Any other error may pass, such as the graph being down.
var ErrBadUpdate = errors.New("bad update")

// Querier runs a GraphQL query or mutation. *graph.Client is one.
type Querier interface {
	Do(ctx context.Context, query string, vars map[string]any, out any) error
}

var _ Querier = (*graph.Client)(nil)

// Changes are the readings one update sets on one machine.
type Changes struct {
	Equipment string    `json:"equipment"`
	Readings  []Reading `json:"readings"`
	Match     *Match    `json:"match,omitempty"` // nil if no rule matched
}

// Reading is one reading's value before and after an update. They are equal
// when the update repeats what the graph already says.
type Reading struct {
	Name string `json:"name"`
	Old  string `json:"old"`
	New  string `json:"new"`

	// The graph's IDs for this machine's value and for its class property.
	PropertyID      string `json:"propertyId"`
	ClassPropertyID string `json:"classPropertyId"`
}

// Service records machine updates in the graph.
type Service struct {
	graph Querier
}

// New returns a Service that writes to g.
func New(g Querier) *Service { return &Service{graph: g} }

// resolve works out which machine and which readings an update is about.
// Machines use the graph's own names for now, so it only copies them. It is
// the one place to change when they report in their own tag names.
func resolve(u messages.Update) (equipment string, readings map[string]string) {
	return u.Equipment, u.Properties
}

// The shape of the read query's data, as Dgraph returns it.
type readData struct {
	Equipment *struct {
		EquipmentClass *struct {
			ID         string `json:"id"`
			Properties []struct {
				ID    string `json:"id"`
				Label string `json:"label"`
			} `json:"properties"`
		} `json:"equipmentClass"`
		Properties []struct {
			ID            string `json:"id"`
			Value         string `json:"value"`
			ClassProperty struct {
				ID string `json:"id"`
			} `json:"classProperty"`
		} `json:"properties"`
	} `json:"equipment"`
	JobOrder *struct {
		ID string `json:"id"`
	} `json:"jobOrder"`
}

// Read checks u against the graph and returns what it would change and the rule
// it sets off, writing nothing. An unknown machine or reading is an
// ErrBadUpdate. A job the graph doesn't know is only logged: the machine
// really is running it.
func (s *Service) Read(ctx context.Context, u messages.Update) (Changes, error) {
	if err := u.Validate(); err != nil {
		return Changes{}, fmt.Errorf("%w: %w", ErrBadUpdate, err)
	}
	equipment, readings := resolve(u)
	jobOrder := readings[messages.PropJobOrder]

	var data readData
	vars := map[string]any{"equipment": equipment, "jobOrder": jobOrder}
	if err := s.graph.Do(ctx, readQuery, vars, &data); err != nil {
		return Changes{}, fmt.Errorf("isa95: read %s: %w", equipment, err)
	}
	machine := data.Equipment
	if machine == nil {
		return Changes{}, fmt.Errorf("%w: unknown equipment %q", ErrBadUpdate, equipment)
	}

	// The readings this type of machine has, by name, and this machine's
	// current values, by class property.
	class, classIDs := "", map[string]string{}
	if machine.EquipmentClass != nil {
		class = machine.EquipmentClass.ID
		for _, p := range machine.EquipmentClass.Properties {
			classIDs[p.Label] = p.ID
		}
	}
	current := map[string]Reading{}
	for _, p := range machine.Properties {
		current[p.ClassProperty.ID] = Reading{PropertyID: p.ID, Old: p.Value}
	}

	before := map[string]string{}
	for name, classID := range classIDs {
		before[name] = current[classID].Old
	}

	changes := Changes{Equipment: equipment}
	changes.Match = match(class, Event{Equipment: equipment, Time: u.Time}, before, readings)
	for _, name := range slices.Sorted(maps.Keys(readings)) {
		classID, ok := classIDs[name]
		if !ok {
			return Changes{}, fmt.Errorf("%w: %q has no reading %q", ErrBadUpdate, equipment, name)
		}
		r, ok := current[classID]
		if !ok {
			// No value yet, so the write creates it.
			r.PropertyID = equipment + "-" + name
		}
		r.Name, r.New, r.ClassPropertyID = name, readings[name], classID
		changes.Readings = append(changes.Readings, r)
	}

	if jobOrder != "" && data.JobOrder == nil {
		slog.WarnContext(ctx, "job order not in the graph", "equipment", equipment, "jobOrder", jobOrder)
	}
	return changes, nil
}

// Write sets every reading in c together. Doing it twice is harmless.
func (s *Service) Write(ctx context.Context, c Changes) error {
	if len(c.Readings) == 0 {
		return nil
	}
	input := make([]map[string]any, len(c.Readings))
	for i, r := range c.Readings {
		input[i] = map[string]any{
			"id":            r.PropertyID,
			"equipment":     map[string]any{"id": c.Equipment},
			"classProperty": map[string]any{"id": r.ClassPropertyID},
			"value":         r.New,
		}
	}
	// The readings are saved together, so one note covers them all.
	input[0]["changeNote"] = graph.ChangeNote(ctx)
	if err := s.graph.Do(ctx, writeMutation, map[string]any{"readings": input}, nil); err != nil {
		return fmt.Errorf("isa95: write %s: %w", c.Equipment, err)
	}
	return nil
}
