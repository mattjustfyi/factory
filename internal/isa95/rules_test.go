package isa95

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/mattjustfyi/factory/internal/messages"
)

func TestRules(t *testing.T) {
	tests := []struct {
		name    string
		class   string
		state   string // before
		job     string // before
		update  map[string]string
		handler string // "" for no match
		wantJob string
	}{
		{"mixer running", "mixer", "idle", "", map[string]string{"state": "running", "jobOrder": "job-1"}, HandlerJobRunning, "job-1"},
		{"oven running", "oven", "done", "job-1", map[string]string{"state": "running", "jobOrder": "job-2"}, HandlerJobRunning, "job-2"},
		{"mixer done", "mixer", "running", "job-1", map[string]string{"state": "done", "jobOrder": "job-1"}, HandlerMixerDone, "job-1"},
		{"oven done", "oven", "running", "job-1", map[string]string{"state": "done", "jobOrder": "job-1"}, HandlerOvenDone, "job-1"},
		{"repeat", "mixer", "done", "job-1", map[string]string{"state": "done", "jobOrder": "job-1"}, "", ""},
		{"done to done with a new job", "mixer", "done", "job-1", map[string]string{"state": "done", "jobOrder": "job-2"}, HandlerMixerDone, "job-2"},
		{"only the state sent", "mixer", "running", "job-1", map[string]string{"state": "done"}, HandlerMixerDone, "job-1"},
		{"only the job sent", "mixer", "done", "job-1", map[string]string{"jobOrder": "job-2"}, HandlerMixerDone, "job-2"},
		{"idle", "mixer", "done", "job-1", map[string]string{"state": "idle"}, "", ""},
		{"class with no rules", "packer", "running", "job-1", map[string]string{"state": "done"}, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := map[string]string{"state": tt.state, "jobOrder": tt.job}
			got := match(tt.class, Event{Equipment: "m-1"}, before, tt.update)
			if tt.handler == "" {
				if got != nil {
					t.Fatalf("matched %+v, want nothing", *got)
				}
				return
			}
			want := Match{Handler: tt.handler, Event: Event{Equipment: "m-1", JobOrder: tt.wantJob}}
			if got == nil || *got != want {
				t.Errorf("got %+v, want %+v", got, want)
			}
		})
	}
}

// Read matches against the values from before the write, and the match
// survives being recorded.
func TestReadMatchesRules(t *testing.T) {
	s := New(newFakeGraph())
	u := running("job-1")
	u.Time = time.Date(2026, 12, 26, 10, 2, 5, 0, time.UTC)

	c, err := record(s, u)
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
	want := Match{HandlerJobRunning, Event{"mixer-1", "job-1", u.Time}}
	if back.Match == nil || *back.Match != want {
		t.Fatalf("match = %+v, want %+v", back.Match, want)
	}

	// The graph now says the same as the update, so a repeat matches nothing.
	again, err := s.Read(context.Background(), u)
	if err != nil || again.Match != nil {
		t.Errorf("repeat: match = %+v, err = %v, want neither", again.Match, err)
	}

	// The next message sends only the state, so the job comes from the graph.
	done, err := s.Read(context.Background(), update("mixer-1", map[string]string{messages.PropState: messages.StateDone}))
	if err != nil {
		t.Fatal(err)
	}
	if done.Match == nil || done.Match.Handler != HandlerMixerDone || done.Match.Event.JobOrder != "job-1" {
		t.Errorf("done: match = %+v", done.Match)
	}
}
