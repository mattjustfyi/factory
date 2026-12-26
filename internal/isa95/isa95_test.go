package isa95

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mattjustfyi/factory/internal/messages"
)

// fakeGraph holds one mixer, mixer-1, and one job, job-1. values are the
// mixer's readings by name, and writes counts the mutations. err, if set, is
// what every request returns.
type fakeGraph struct {
	values map[string]string
	writes int
	err    error
}

func newFakeGraph() *fakeGraph {
	return &fakeGraph{values: map[string]string{"state": "idle", "jobOrder": ""}}
}

func (f *fakeGraph) Do(_ context.Context, query string, vars map[string]any, out any) error {
	if f.err != nil {
		return f.err
	}
	if query == writeMutation {
		f.writes++
		for _, in := range vars["readings"].([]map[string]any) {
			name, _ := strings.CutPrefix(in["id"].(string), "mixer-1-")
			f.values[name] = in["value"].(string)
		}
		return nil
	}

	data := map[string]any{}
	if vars["equipment"] == "mixer-1" {
		var props []any
		for name, value := range f.values {
			props = append(props, map[string]any{
				"id": "mixer-1-" + name, "value": value,
				"classProperty": map[string]any{"id": "mixer-" + name},
			})
		}
		data["equipment"] = map[string]any{
			"equipmentClass": map[string]any{"id": "mixer", "properties": []any{
				map[string]any{"id": "mixer-state", "label": "state"},
				map[string]any{"id": "mixer-jobOrder", "label": "jobOrder"},
			}},
			"properties": props,
		}
	}
	if vars["jobOrder"] == "job-1" {
		data["jobOrder"] = map[string]any{"id": "job-1"}
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}

func update(equipment string, props map[string]string) messages.Update {
	return messages.Update{Equipment: equipment, Time: time.Now(), Properties: props}
}

func running(job string) messages.Update {
	return update("mixer-1", map[string]string{"state": "running", "jobOrder": job})
}

func record(s *Service, u messages.Update) (Changes, error) {
	c, err := s.Read(context.Background(), u)
	if err != nil {
		return Changes{}, err
	}
	return c, s.Write(context.Background(), c)
}

// oldNew lists each reading as "name old>new".
func oldNew(c Changes) []string {
	var out []string
	for _, r := range c.Readings {
		out = append(out, r.Name+" "+r.Old+">"+r.New)
	}
	return out
}

// captureLog sends the default logger to a buffer for the rest of the test.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	buf := &bytes.Buffer{}
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(buf, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	return buf
}

func TestGoodUpdate(t *testing.T) {
	log := captureLog(t)
	g := newFakeGraph()
	c, err := record(New(g), running("job-1"))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"jobOrder >job-1", "state idle>running"}; !slices.Equal(oldNew(c), want) {
		t.Errorf("changes = %q, want %q", oldNew(c), want)
	}
	if g.writes != 1 || g.values["state"] != "running" || g.values["jobOrder"] != "job-1" {
		t.Errorf("after %d writes, values = %v", g.writes, g.values)
	}
	if log.Len() != 0 {
		t.Errorf("logged %s", log)
	}
}

func TestSameUpdateTwice(t *testing.T) {
	g := newFakeGraph()
	s := New(g)
	u := running("job-1")
	if _, err := record(s, u); err != nil {
		t.Fatal(err)
	}
	c, err := record(s, u)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range c.Readings {
		if r.Old != r.New {
			t.Errorf("%s: old %q, new %q, want them to match", r.Name, r.Old, r.New)
		}
	}
}

// The caller records Changes between the two calls, so they must survive JSON.
func TestChangesSurviveJSON(t *testing.T) {
	s := New(newFakeGraph())
	c, err := s.Read(context.Background(), running("job-1"))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	var back Changes
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if back.Equipment != c.Equipment || !slices.Equal(back.Readings, c.Readings) {
		t.Errorf("got %+v, want %+v", back, c)
	}
}

func TestReadingWithNoValueYet(t *testing.T) {
	g := &fakeGraph{values: map[string]string{}}
	c, err := record(New(g), running("job-1"))
	if err != nil {
		t.Fatal(err)
	}
	if c.Readings[1].PropertyID != "mixer-1-state" || g.values["state"] != "running" {
		t.Errorf("changes = %+v, values = %v", c, g.values)
	}
}

func TestBadUpdates(t *testing.T) {
	for name, u := range map[string]messages.Update{
		"unknown machine": update("mixer-9", map[string]string{"state": "running"}),
		"unknown reading": update("mixer-1", map[string]string{"state": "running", "temperature": "20"}),
		"no readings":     update("mixer-1", nil),
	} {
		t.Run(name, func(t *testing.T) {
			g := newFakeGraph()
			_, err := record(New(g), u)
			if !errors.Is(err, ErrBadUpdate) {
				t.Errorf("err = %v, want ErrBadUpdate", err)
			}
			if g.writes != 0 {
				t.Errorf("%d writes, want none", g.writes)
			}
		})
	}
}

func TestUnknownJobIsRecordedWithWarning(t *testing.T) {
	log := captureLog(t)
	g := newFakeGraph()
	if _, err := record(New(g), running("test-job-1")); err != nil {
		t.Fatal(err)
	}
	if g.values["jobOrder"] != "test-job-1" {
		t.Errorf("values = %v", g.values)
	}
	if !strings.Contains(log.String(), "level=WARN") || !strings.Contains(log.String(), "test-job-1") {
		t.Errorf("log = %q", log)
	}
}

func TestGraphDown(t *testing.T) {
	down := errors.New("connection refused")
	s := New(&fakeGraph{err: down})
	_, readErr := s.Read(context.Background(), running("job-1"))
	writeErr := s.Write(context.Background(), Changes{Equipment: "mixer-1", Readings: []Reading{{Name: "state"}}})
	for _, err := range []error{readErr, writeErr} {
		if !errors.Is(err, down) || errors.Is(err, ErrBadUpdate) {
			t.Errorf("err = %v, want the graph's error, not ErrBadUpdate", err)
		}
	}
}

func TestWriteNothing(t *testing.T) {
	g := newFakeGraph()
	if err := New(g).Write(context.Background(), Changes{Equipment: "mixer-1"}); err != nil || g.writes != 0 {
		t.Errorf("Write = %v after %d writes, want nothing sent", err, g.writes)
	}
}
