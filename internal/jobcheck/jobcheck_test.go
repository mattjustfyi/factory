package jobcheck

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/mattjustfyi/factory/internal/dispatch"
	"github.com/mattjustfyi/factory/internal/messages"
)

// fakeJob is the one job in a fakeGraph. A nil *fakeJob is a job that's gone,
// and an empty machine is a job on no machine.
type fakeJob struct{ status, machine string }

type fakeGraph struct {
	job      *fakeJob
	problem  Problem
	marked   []map[string]any
	unmarked []map[string]any
	err      error
}

func (f *fakeGraph) Do(_ context.Context, query string, vars map[string]any, out any) error {
	if f.err != nil {
		return f.err
	}
	switch query {
	case readQuery:
		var found any
		if f.job != nil {
			job := map[string]any{"dispatchStatus": f.job.status}
			if f.problem != "" {
				job["problem"] = f.problem
			}
			if f.job.machine != "" {
				job["equipment"] = map[string]any{"id": f.job.machine}
			}
			found = job
		}
		raw, err := json.Marshal(map[string]any{"getJobOrder": found})
		if err != nil {
			return err
		}
		return json.Unmarshal(raw, out)
	case markMutation:
		f.marked = append(f.marked, vars)
		return nil
	case unmarkMutation:
		f.unmarked = append(f.unmarked, vars)
		return nil
	}
	return fmt.Errorf("unexpected query: %s", query)
}

// fakeMachine gives one answer. meanwhile, if set, runs while it's being asked.
// sendErr is what a send returns.
type fakeMachine struct {
	status    dispatch.Status
	err       error
	meanwhile func()
	asked     []string
	sendErr   error
	sent      []string
}

func (f *fakeMachine) Send(_ context.Context, machine, job string) error {
	f.sent = append(f.sent, machine+" "+job)
	return f.sendErr
}

func (f *fakeMachine) Status(_ context.Context, machine string) (dispatch.Status, error) {
	f.asked = append(f.asked, machine)
	if f.meanwhile != nil {
		f.meanwhile()
	}
	return f.status, f.err
}

var finished = time.Date(2026, 12, 27, 10, 0, 5, 0, time.UTC)

func says(state, job string) *fakeMachine {
	status := dispatch.Status{State: state, JobOrder: job}
	if state == messages.StateDone {
		status.Finished = finished
	}
	return &fakeMachine{status: status}
}

func look(t *testing.T, g *fakeGraph, m *fakeMachine) Finding {
	t.Helper()
	found, err := New(g, m).Look(context.Background(), "job-1")
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func TestLook(t *testing.T) {
	cases := map[string]struct {
		machine *fakeMachine
		want    Problem
	}{
		"running this job":    {says(messages.StateRunning, "job-1"), Late},
		"running another job": {says(messages.StateRunning, "job-2"), Stuck},
		"done another job":    {says(messages.StateDone, "job-0"), Stuck},
		"idle":                {says(messages.StateIdle, ""), Stuck},
		"no answer":           {&fakeMachine{err: errors.New("down")}, NotResponding},
	}
	// The job may or may not have been recorded as running.
	for _, status := range []string{"Waiting", "Running"} {
		for name, c := range cases {
			found := look(t, &fakeGraph{job: &fakeJob{status, "mixer-1"}}, c.machine)
			if found.Problem != c.want || found.Done != nil {
				t.Errorf("%s, job %s: got %+v, want %s", name, status, found, c.want)
			}
		}
	}
}

func TestLookFindsDone(t *testing.T) {
	m := says(messages.StateDone, "job-1")
	found := look(t, &fakeGraph{job: &fakeJob{"Running", "mixer-1"}}, m)
	if found.Problem != Late || found.Done == nil {
		t.Fatalf("got %+v", found)
	}
	if len(m.asked) != 1 || m.asked[0] != "mixer-1" {
		t.Errorf("asked %v", m.asked)
	}

	// Restate records the finding as JSON, and the machine's time must survive.
	raw, err := json.Marshal(found)
	if err != nil {
		t.Fatal(err)
	}
	var back Finding
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	u := back.Done
	if u.Equipment != "mixer-1" || !u.Time.Equal(finished) ||
		u.Properties[messages.PropState] != messages.StateDone || u.Properties[messages.PropJobOrder] != "job-1" {
		t.Errorf("done = %+v", u)
	}
}

func TestLookDoneWithoutTime(t *testing.T) {
	m := says(messages.StateDone, "job-1")
	m.status.Finished = time.Time{}
	found := look(t, &fakeGraph{job: &fakeJob{"Running", "mixer-1"}}, m)
	if found.Done == nil || found.Done.Validate() != nil {
		t.Errorf("got %+v", found)
	}
}

func TestNothingToCheck(t *testing.T) {
	for name, job := range map[string]*fakeJob{
		"completed":     {"Completed", "mixer-1"},
		"gone":          nil,
		"on no machine": {"Waiting", ""},
	} {
		m := says(messages.StateIdle, "")
		if found := look(t, &fakeGraph{job: job}, m); found != (Finding{}) || len(m.asked) != 0 {
			t.Errorf("%s: got %+v, asked %v", name, found, m.asked)
		}
	}
}

func TestChangedWhileAsking(t *testing.T) {
	for name, change := range map[string]func(*fakeJob){
		"finished":                 func(j *fakeJob) { j.status = "Completed" },
		"taken off a busy machine": func(j *fakeJob) { j.machine = "" },
		"moved to another":         func(j *fakeJob) { j.machine = "mixer-2" },
	} {
		g := &fakeGraph{job: &fakeJob{"Running", "mixer-1"}}
		m := says(messages.StateDone, "job-1")
		m.meanwhile = func() { change(g.job) }
		if found := look(t, g, m); found != (Finding{}) {
			t.Errorf("%s: got %+v", name, found)
		}
	}
}

func TestGraphDown(t *testing.T) {
	s := New(&fakeGraph{err: errors.New("down")}, says(messages.StateIdle, ""))
	if _, err := s.Look(context.Background(), "job-1"); err == nil {
		t.Error("Look: no error")
	}
	if err := s.Mark(context.Background(), "job-1", Stuck); err == nil {
		t.Error("Mark: no error")
	}
}

func TestMark(t *testing.T) {
	g := &fakeGraph{}
	if err := New(g, nil).Mark(context.Background(), "job-1", Stuck); err != nil {
		t.Fatal(err)
	}
	if len(g.marked) != 1 || g.marked[0]["jobOrder"] != "job-1" || g.marked[0]["problem"] != Stuck {
		t.Errorf("marked %v", g.marked)
	}
}

func TestSendAgain(t *testing.T) {
	cases := map[string]struct {
		job     *fakeJob
		problem Problem
		sendErr error
		sends   bool // the machine is sent the job
		taken   bool
	}{
		"stuck":           {job: &fakeJob{"Running", "mixer-1"}, problem: Stuck, sends: true, taken: true},
		"never started":   {job: &fakeJob{"Waiting", "mixer-1"}, problem: Stuck, sends: true, taken: true},
		"machine down":    {job: &fakeJob{"Running", "mixer-1"}, problem: Stuck, sendErr: errors.New("down"), sends: true},
		"machine busy":    {job: &fakeJob{"Running", "mixer-1"}, problem: Stuck, sendErr: dispatch.ErrBusy, sends: true},
		"no longer stuck": {job: &fakeJob{"Running", "mixer-1"}},
		"late":            {job: &fakeJob{"Running", "mixer-1"}, problem: Late},
		"not responding":  {job: &fakeJob{"Running", "mixer-1"}, problem: NotResponding},
		"completed":       {job: &fakeJob{"Completed", "mixer-1"}, problem: Stuck},
		"gone":            {},
		"on no machine":   {job: &fakeJob{"Waiting", ""}, problem: Stuck},
	}
	for name, c := range cases {
		m := &fakeMachine{sendErr: c.sendErr}
		taken, err := New(&fakeGraph{job: c.job, problem: c.problem}, m).SendAgain(context.Background(), "job-1")
		if err != nil || taken != c.taken {
			t.Errorf("%s: taken %v, err %v", name, taken, err)
		}
		if c.sends != (len(m.sent) == 1) || (c.sends && m.sent[0] != "mixer-1 job-1") {
			t.Errorf("%s: sent %v", name, m.sent)
		}
	}
}

func TestSendAgainGraphDown(t *testing.T) {
	m := &fakeMachine{}
	s := New(&fakeGraph{err: errors.New("down")}, m)
	if _, err := s.SendAgain(context.Background(), "job-1"); err == nil || len(m.sent) != 0 {
		t.Errorf("err %v, sent %v", err, m.sent)
	}
	if err := s.Unmark(context.Background(), "job-1"); err == nil {
		t.Error("Unmark: no error")
	}
}

func TestUnmark(t *testing.T) {
	g := &fakeGraph{}
	if err := New(g, nil).Unmark(context.Background(), "job-1"); err != nil {
		t.Fatal(err)
	}
	if len(g.unmarked) != 1 || g.unmarked[0]["jobOrder"] != "job-1" {
		t.Errorf("unmarked %v", g.unmarked)
	}
}
