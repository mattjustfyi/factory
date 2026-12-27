package main

import (
	"context"
	"errors"

	restate "github.com/restatedev/sdk-go"

	"github.com/mattjustfyi/factory/internal/dispatch"
	"github.com/mattjustfyi/factory/internal/isa95"
	"github.com/mattjustfyi/factory/internal/workflows"
)

// Machine is the Restate virtual object that picks and finishes a machine's
// jobs. Its key is the equipment ID, so each machine has one job picked at a
// time. It has its own queue, apart from Equipment's, so a send that's being
// retried doesn't stop the machine's readings being saved.
type Machine struct {
	service *workflows.Service
	sender  *dispatch.Sender
}

// StartNext sends the machine its next job, if it's free and one is ready.
// Asking the machine is how we find out it's free: the graph can be a moment
// behind. A busy machine leaves the job waiting with no machine. Until it
// answers, Restate retries and the claim stays, as the machine may have the
// job.
func (m *Machine) StartNext(ctx restate.ObjectContext) error {
	equipment := restate.Key(ctx)
	job, err := restate.Run(ctx, func(rc restate.RunContext) (workflows.Job, error) {
		return m.service.Next(rc, equipment)
	}, restate.WithName("next"))
	if err != nil {
		return err
	}
	if job.ID == "" {
		ctx.Log().Info("nothing to send", "equipment", equipment)
		return nil
	}
	claimed, err := restate.Run(ctx, func(rc restate.RunContext) (bool, error) {
		return m.service.Claim(rc, job)
	}, restate.WithName("claim"))
	if err != nil {
		return err
	}
	if !claimed {
		ctx.Log().Warn("job taken or gone, nothing sent", "job", job.ID, "equipment", equipment)
		return nil
	}
	// Before the send, which doesn't finish while the machine is down.
	scheduleCheck(ctx, job.ID)
	taken, err := restate.Run(ctx, func(rc restate.RunContext) (bool, error) {
		return m.send(rc, job)
	}, restate.WithName("send"))
	if err != nil {
		return err
	}
	if taken {
		ctx.Log().Info("job sent", "job", job.ID, "equipment", equipment)
		return nil
	}
	ctx.Log().Info("machine busy, job left waiting", "job", job.ID, "equipment", equipment)
	return restate.RunVoid(ctx, func(rc restate.RunContext) error {
		return m.service.Clear(rc, job)
	}, restate.WithName("clear"))
}

// JobRunning records that the machine has started a job. A rule will send it;
// the machine ID is the key, whatever the event says.
func (m *Machine) JobRunning(ctx restate.ObjectContext, e isa95.Event) error {
	e.Equipment = restate.Key(ctx)
	skip, err := restate.Run(ctx, func(rc restate.RunContext) (string, error) {
		return m.service.Running(rc, e)
	}, restate.WithName("running"))
	if err != nil {
		return err
	}
	if skip != "" {
		ctx.Log().Warn("running job not recorded", "equipment", e.Equipment, "jobOrder", e.JobOrder, "reason", skip)
	}
	return nil
}

// MixerDone records a finished mix job, then asks for the next job for the
// mixer, and for its line's oven, which may have been waiting for this dough.
func (m *Machine) MixerDone(ctx restate.ObjectContext, e isa95.Event) error {
	done, err := m.finish(ctx, e)
	if err != nil {
		return err
	}
	startNext(ctx, restate.Key(ctx))
	if done.Oven != "" {
		startNext(ctx, done.Oven)
	}
	return nil
}

// OvenDone records a finished bake job, then asks for the oven's next one, and
// for the order to be completed if that was its last batch.
func (m *Machine) OvenDone(ctx restate.ObjectContext, e isa95.Event) error {
	done, err := m.finish(ctx, e)
	if err != nil {
		return err
	}
	startNext(ctx, restate.Key(ctx))
	// Empty if there was nothing to record.
	if done.Order != "" {
		restate.ObjectSend(ctx, "Order", done.Order, "Complete").Send(restate.Void{})
	}
	return nil
}

// startNext is a one-way send, so no machine waits for another.
func startNext(ctx restate.ObjectContext, equipment string) {
	restate.ObjectSend(ctx, "Machine", equipment, "StartNext").Send(restate.Void{})
}

// finish records what a done job did: its lots, then its response, then the job
// as completed, each a recorded step. Dgraph doesn't undo one write when a
// later one fails, so each is safe to make again, and the amounts come from the
// recorded read.
func (m *Machine) finish(ctx restate.ObjectContext, e isa95.Event) (workflows.Finished, error) {
	e.Equipment = restate.Key(ctx)
	done, err := restate.Run(ctx, func(rc restate.RunContext) (workflows.Finished, error) {
		return m.service.ReadFinished(rc, e)
	}, restate.WithName("read"))
	if err != nil {
		return done, err
	}
	if done.Skip != "" {
		ctx.Log().Warn("finished job not recorded", "equipment", e.Equipment, "jobOrder", e.JobOrder, "reason", done.Skip)
		return done, nil
	}
	if len(done.Shortages) > 0 {
		ctx.Log().Warn("stock ran short", "jobOrder", e.JobOrder, "shortages", done.Shortages)
	}
	err = restate.RunVoid(ctx, func(rc restate.RunContext) error {
		return m.service.WriteLots(rc, done)
	}, restate.WithName("lots"))
	if err != nil {
		return done, err
	}
	err = restate.RunVoid(ctx, func(rc restate.RunContext) error {
		return m.service.WriteResponse(rc, e, done)
	}, restate.WithName("response"))
	if err != nil {
		return done, err
	}
	err = restate.RunVoid(ctx, func(rc restate.RunContext) error {
		return m.service.MarkCompleted(rc, e, done)
	}, restate.WithName("completed"))
	if err != nil {
		return done, err
	}
	ctx.Log().Info("job recorded", "equipment", e.Equipment, "jobOrder", e.JobOrder)
	return done, nil
}

// send reports whether the machine took the job. A busy machine isn't an
// error, so Restate records the answer rather than retrying.
func (m *Machine) send(ctx context.Context, job workflows.Job) (bool, error) {
	err := m.sender.Send(ctx, job.Equipment, job.ID)
	if errors.Is(err, dispatch.ErrBusy) {
		return false, nil
	}
	return err == nil, err
}
