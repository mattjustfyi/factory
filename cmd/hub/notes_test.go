package main

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/mattjustfyi/factory/internal/graph"
	"github.com/mattjustfyi/factory/internal/isa95"
	"github.com/mattjustfyi/factory/internal/jobcheck"
	"github.com/mattjustfyi/factory/internal/workflows"
)

var mutationName = regexp.MustCompile(`(?m)^mutation (\w+)`)

// noteGraph checks that each mutation it's sent carries its context's note.
type noteGraph struct {
	t    *testing.T
	seen map[string]bool
}

func (g noteGraph) Do(_ context.Context, query string, vars map[string]any, _ any) error {
	m := mutationName.FindStringSubmatch(query)
	if m == nil {
		return nil
	}
	g.seen[m[1]] = true
	raw, _ := json.Marshal(vars)
	var sent map[string]any
	json.Unmarshal(raw, &sent)
	text := findNote(sent)
	var note graph.Note
	if err := json.Unmarshal([]byte(text), &note); err != nil {
		g.t.Errorf("%s: note %q: %v", m[1], text, err)
	}
	if note.Service != "hub" || note.By != "Tester" || note.Source != "page-test" || note.At == "" {
		g.t.Errorf("%s: note = %+v", m[1], note)
	}
	// Dgraph commits each update in a mutation separately.
	if n := strings.Count(query, "  update"); n != strings.Count(query, "changeNote: $note") {
		g.t.Errorf("%s has %d updates, and not a note on each", m[1], n)
	}
	return nil
}

// findNote returns the note among a mutation's variables: $note, or the
// changeNote in one of its input objects.
func findNote(v any) string {
	switch v := v.(type) {
	case map[string]any:
		for _, name := range []string{"note", "changeNote"} {
			if s, ok := v[name].(string); ok {
				return s
			}
		}
		for _, child := range v {
			if s := findNote(child); s != "" {
				return s
			}
		}
	case []any:
		for _, child := range v {
			if s := findNote(child); s != "" {
				return s
			}
		}
	}
	return ""
}

// Every mutation the hub has carries a note, or its change would be unknown in
// the audit trail. After adding one, call it here.
func TestEveryMutationCarriesANote(t *testing.T) {
	g := noteGraph{t, map[string]bool{}}
	ctx := graph.WithSource(graph.WithNote(t.Context(), graph.Note{Service: "hub", By: "Tester"}), "page-test")
	w, e := workflows.New(g), isa95.Event{Equipment: "mixer-1", JobOrder: "job"}
	done := workflows.Finished{Order: "order", Lots: []workflows.Lot{{ID: "a"}, {ID: "b"}}}
	jobs := jobcheck.New(g, nil)
	w.Claim(ctx, workflows.Job{ID: "job", Equipment: "mixer-1"})
	for _, err := range []error{
		w.Write(ctx, workflows.Order{ID: "order", Quantity: 100}),
		w.Clear(ctx, workflows.Job{ID: "job", Equipment: "mixer-1"}),
		w.WriteLots(ctx, done),
		w.WriteResponse(ctx, e, done),
		w.MarkCompleted(ctx, e, done),
		w.CompleteOrder(ctx, "order"),
		jobs.Mark(ctx, "job", jobcheck.Stuck),
		jobs.Unmark(ctx, "job"),
		isa95.New(g).Write(ctx, isa95.Changes{Equipment: "mixer-1", Readings: []isa95.Reading{{Name: "state"}}}),
	} {
		if err != nil {
			t.Error(err)
		}
	}
	// Running reads the job first, so it needs a graph that has one.
	workflows.New(runningGraph{g}).Running(ctx, e)

	err := filepath.WalkDir("../../internal", func(path string, d fs.DirEntry, err error) error {
		if err != nil || filepath.Ext(path) != ".graphql" {
			return err
		}
		file, err := os.ReadFile(path)
		if m := mutationName.FindSubmatch(file); m != nil && !g.seen[string(m[1])] {
			t.Errorf("%s: %s isn't tested here", path, m[1])
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// runningGraph answers a read with a mix job.
type runningGraph struct{ noteGraph }

func (g runningGraph) Do(ctx context.Context, query string, vars map[string]any, out any) error {
	if out == nil {
		return g.noteGraph.Do(ctx, query, vars, out)
	}
	return json.Unmarshal([]byte(`{"machine": {"equipmentClass": {"id": "mixer"}},
		"job": {"workMaster": {"equipmentClass": {"id": "mixer"}}}}`), out)
}
