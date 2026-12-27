package main

import (
	"time"

	restate "github.com/restatedev/sdk-go"

	"github.com/mattjustfyi/factory/internal/jobcheck"
)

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
	found, err := restate.Run(ctx, func(rc restate.RunContext) (jobcheck.Finding, error) {
		return c.service.Look(rc, job)
	}, restate.WithName("look"))
	if err != nil {
		return err
	}
	if found.Problem == "" {
		return nil
	}
	ctx.Log().Warn("job not finished", "jobOrder", job, "problem", found.Problem)
	err = restate.RunVoid(ctx, func(rc restate.RunContext) error {
		return c.service.Mark(rc, job, found.Problem)
	}, restate.WithName("mark"))
	if err != nil {
		return err
	}
	if found.Done != nil {
		restate.ObjectSend(ctx, "Equipment", found.Done.Equipment, "Update").Send(*found.Done)
	}
	scheduleCheck(ctx, job)
	return nil
}

// scheduleCheck asks for a job to be checked later. It's a delayed call, not a
// sleep, so no run is in progress while it waits and the hub can be deployed.
func scheduleCheck(ctx restate.ObjectContext, job string) {
	restate.ObjectSend(ctx, "JobCheck", job, "Check").Send(restate.Void{}, restate.WithDelay(checkEvery))
}
