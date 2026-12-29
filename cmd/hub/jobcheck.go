package main

import (
	"time"

	restate "github.com/restatedev/sdk-go"

	"github.com/mattjustfyi/factory/internal/jobcheck"
)

// foundWhy is each problem as the audit trail's reason for marking it.
var foundWhy = map[jobcheck.Problem]string{
	jobcheck.Late:          "the job was taking longer than expected",
	jobcheck.Stuck:         "its machine no longer had the job",
	jobcheck.NotResponding: "its machine didn't answer",
}

// checkEvery is how long after a job is sent it's first checked, and the time
// between checks.
const checkEvery = 30 * time.Second

// JobCheck is the stuck job check's Restate virtual object, an add-on to the
// data hub. Its key is the job ID. It has its own queue, so it never waits
// behind a send that Machine is retrying.
type JobCheck struct {
	service *jobcheck.Service
}

// Check marks what's wrong with a job that hasn't finished, and schedules the
// next check. A "done" the hub missed goes to Equipment, to be recorded like
// any other machine message.
func (c *JobCheck) Check(ctx restate.ObjectContext) error {
	job := restate.Key(ctx)
	ctx = aboutJob(ctx, job)
	found, err := step(ctx, "look", func(rc restate.RunContext) (jobcheck.Finding, error) {
		return c.service.Look(rc, job)
	})
	if err != nil {
		return err
	}
	if found.Problem == "" {
		return nil
	}
	ctx.Log().WarnContext(ctx, "job not finished", "jobOrder", job, "problem", found.Problem)
	ctx = changing(ctx, "Check", foundWhy[found.Problem], job)
	err = stepVoid(ctx, "mark", func(rc restate.RunContext) error {
		return c.service.Mark(rc, job, found.Problem)
	})
	if err != nil {
		return err
	}
	if found.Done != nil {
		restate.ObjectSend(ctx, "Equipment", found.Done.Equipment, "Update").Send(*found.Done)
	}
	scheduleCheck(ctx, job)
	return nil
}

// SendAgain sends a stuck job to its machine again, for a person who pressed
// the button. Several presses are handled one at a time, so once the machine
// has taken the job the later ones find nothing to do. The job's checks are
// already scheduled, so it needs no new ones.
func (c *JobCheck) SendAgain(ctx restate.ObjectContext) error {
	job := restate.Key(ctx)
	ctx = aboutJob(ctx, job)
	sent, err := step(ctx, "send", func(rc restate.RunContext) (bool, error) {
		return c.service.SendAgain(labelled(rc), job)
	})
	if err != nil || !sent {
		return err
	}
	ctx = changing(ctx, "SendAgain", "someone pressed Send job again", job)
	return stepVoid(ctx, "unmark", func(rc restate.RunContext) error {
		return c.service.Unmark(labelled(rc), job)
	})
}

// scheduleCheck asks for a job to be checked later. It's a delayed call, not a
// sleep, so no run is in progress while it waits and the hub can be deployed.
func scheduleCheck(ctx restate.ObjectContext, job string) {
	restate.ObjectSend(ctx, "JobCheck", job, "Check").Send(restate.Void{}, restate.WithDelay(checkEvery))
}
