// Package messages is the shape of the messages machines publish to Redpanda.
// The machine simulators write them and, from stage 4, the mini ISA-95
// service reads them, so both sides share this one definition.
package messages

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Topic is the Redpanda topic every machine publishes to. The message key is
// the equipment ID.
const Topic = "machine-updates"

// Reading names every machine type defines (see stage 1a).
const (
	PropState    = "state"
	PropJobOrder = "jobOrder"
)

// Values of the state reading.
const (
	StateIdle    = "idle"
	StateRunning = "running"
	StateDone    = "done"
)

// timeLayout is UTC to the millisecond, such as 2026-12-21T14:25:01.042Z.
const timeLayout = "2006-01-02T15:04:05.000Z07:00"

// Update is one machine's report of the readings that changed at one moment.
// All values are strings for now.
type Update struct {
	Equipment  string
	Time       time.Time
	Properties map[string]string
}

// wire is the JSON form of an Update.
type wire struct {
	Equipment  string            `json:"equipment"`
	Time       string            `json:"time"`
	Properties map[string]string `json:"properties"`
}

// Key is the Kafka message key: the equipment ID.
func (u Update) Key() []byte { return []byte(u.Equipment) }

// Validate reports whether the update is complete enough to send or act on.
func (u Update) Validate() error {
	switch {
	case u.Equipment == "":
		return errors.New("messages: equipment is empty")
	case u.Time.IsZero():
		return errors.New("messages: time is not set")
	case len(u.Properties) == 0:
		return errors.New("messages: no properties")
	}
	for name := range u.Properties {
		if name == "" {
			return errors.New("messages: empty property name")
		}
	}
	return nil
}

// MarshalJSON writes the time in UTC to the millisecond.
func (u Update) MarshalJSON() ([]byte, error) {
	if err := u.Validate(); err != nil {
		return nil, err
	}
	return json.Marshal(wire{u.Equipment, u.Time.UTC().Format(timeLayout), u.Properties})
}

// UnmarshalJSON refuses unknown fields and incomplete updates.
func (u *Update) UnmarshalJSON(data []byte) error {
	var w wire
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&w); err != nil {
		return fmt.Errorf("messages: %w", err)
	}
	t, err := time.Parse(time.RFC3339Nano, w.Time)
	if err != nil {
		return fmt.Errorf("messages: bad time %q: %w", w.Time, err)
	}
	got := Update{Equipment: w.Equipment, Time: t.UTC(), Properties: w.Properties}
	if err := got.Validate(); err != nil {
		return err
	}
	*u = got
	return nil
}
