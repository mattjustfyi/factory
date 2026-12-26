package isa95

import (
	"maps"
	"time"

	"github.com/mattjustfyi/factory/internal/messages"
)

// The handlers a rule can start, by the names Restate calls them by.
const (
	HandlerJobRunning = "JobRunning"
	HandlerMixerDone  = "MixerDone"
	HandlerOvenDone   = "OvenDone"
)

// The equipment classes that have rules, by their IDs in the graph.
const (
	classMixer = "mixer"
	classOven  = "oven"
)

// rules is the handler to start when a machine of a class changes to a state.
// Rules belong to the class, so they apply to every mixer or oven.
var rules = map[struct{ class, state string }]string{
	{classMixer, messages.StateRunning}: HandlerJobRunning,
	{classOven, messages.StateRunning}:  HandlerJobRunning,
	{classMixer, messages.StateDone}:    HandlerMixerDone,
	{classOven, messages.StateDone}:     HandlerOvenDone,
}

// Match is a rule that an update set off: the handler to start, and what to
// send it.
type Match struct {
	Handler string `json:"handler"`
	Event   Event  `json:"event"`
}

// Event is what a rule sends its handler.
type Event struct {
	Equipment string    `json:"equipment"`
	JobOrder  string    `json:"jobOrder"`
	Time      time.Time `json:"time"` // the machine's time, not the hub's
}

// match returns the rule set off by u, or nil for none. before holds the
// machine's readings by name, and readings the ones u sets.
//
// A rule needs the state or the job to have changed. A new job counts even if
// the state is the same: after a lost "running" message, a machine goes from
// done to done.
func match(class string, u Event, before, readings map[string]string) *Match {
	after := maps.Clone(before)
	maps.Copy(after, readings)
	state, job := after[messages.PropState], after[messages.PropJobOrder]
	if state == before[messages.PropState] && job == before[messages.PropJobOrder] {
		return nil
	}
	handler, ok := rules[struct{ class, state string }{class, state}]
	if !ok {
		return nil
	}
	u.JobOrder = job
	return &Match{Handler: handler, Event: u}
}
