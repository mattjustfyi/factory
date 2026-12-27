package main

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	restate "github.com/restatedev/sdk-go"

	"github.com/mattjustfyi/factory/internal/isa95"
	"github.com/mattjustfyi/factory/internal/messages"
)

// fakeGraph knows one machine, mixer-1, with one reading, state. err, if set,
// is what every request returns.
type fakeGraph struct{ err error }

func (f fakeGraph) Do(_ context.Context, _ string, vars map[string]any, out any) error {
	if f.err != nil {
		return f.err
	}
	if vars["equipment"] != "mixer-1" {
		return nil
	}
	return json.Unmarshal([]byte(`{"equipment": {"equipmentClass":
		{"properties": [{"id": "mixer-state", "label": "state"}]}}}`), out)
}

func update(equipment, reading string) messages.Update {
	return messages.Update{Equipment: equipment, Time: time.Now(), Properties: map[string]string{reading: "running"}}
}

func TestReadErrors(t *testing.T) {
	down := errors.New("connection refused")
	tests := []struct {
		name     string
		key      string
		update   messages.Update
		graphErr error
		failed   bool
		terminal bool
	}{
		{name: "good update", key: "mixer-1", update: update("mixer-1", "state")},
		{name: "unknown machine", key: "mixer-9", update: update("mixer-9", "state"), failed: true, terminal: true},
		{name: "unknown reading", key: "mixer-1", update: update("mixer-1", "colour"), failed: true, terminal: true},
		{name: "key for another machine", key: "oven-1", update: update("mixer-1", "state"), failed: true, terminal: true},
		{name: "no key", key: "", update: update("mixer-1", "state"), failed: true, terminal: true},
		{name: "graph down", key: "mixer-1", update: update("mixer-1", "state"), graphErr: down, failed: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := &Equipment{service: isa95.New(fakeGraph{err: tt.graphErr})}
			_, err := e.read(context.Background(), tt.key, tt.update)
			if (err != nil) != tt.failed {
				t.Fatalf("err = %v, want failed = %v", err, tt.failed)
			}
			if got := restate.IsTerminalError(err); got != tt.terminal {
				t.Errorf("terminal = %v, want %v (err = %v)", got, tt.terminal, err)
			}
		})
	}
}

// A rule names its handler as text, so a wrong name would only show up once a
// send to it failed.
func TestRuleHandlersExist(t *testing.T) {
	for _, name := range []string{isa95.HandlerJobRunning, isa95.HandlerMixerDone, isa95.HandlerOvenDone} {
		if _, ok := reflect.TypeFor[*Machine]().MethodByName(name); !ok {
			t.Errorf("Machine has no handler %q", name)
		}
	}
}
