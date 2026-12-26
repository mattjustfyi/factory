package main

import (
	"context"
	"errors"

	restate "github.com/restatedev/sdk-go"

	"github.com/mattjustfyi/factory/internal/dispatch"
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

// send reports whether the machine took the job. A busy machine isn't an
// error, so Restate records the answer rather than retrying.
func (m *Machine) send(ctx context.Context, job workflows.Job) (bool, error) {
	err := m.sender.Send(ctx, job.Equipment, job.ID)
	if errors.Is(err, dispatch.ErrBusy) {
		return false, nil
	}
	return err == nil, err
}
