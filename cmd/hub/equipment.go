package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	restate "github.com/restatedev/sdk-go"

	"github.com/mattjustfyi/factory/internal/isa95"
	"github.com/mattjustfyi/factory/internal/messages"
)

// Equipment is the Restate virtual object that machine updates arrive at. Its
// key is the equipment ID, so Restate hands over one update at a time for each
// machine. The type and method names are the names Restate calls it by.
//
// A message that isn't a readable update never gets this far: the SDK fails it
// for good when it can't decode it.
type Equipment struct {
	service *isa95.Service
}

// Update records one machine's update. Reading and writing the graph are each
// a recorded step, so a write that is tried again still has the old values.
// A rule the update sets off starts its handler on Machine.
func (e *Equipment) Update(ctx restate.ObjectContext, u messages.Update) error {
	key := restate.Key(ctx)
	ctx = aboutJob(ctx, u.Properties[messages.PropJobOrder])
	ctx = changing(ctx, "Update", key+" sent a message", u.Properties[messages.PropJobOrder])
	changes, err := step(ctx, "read", func(rc restate.RunContext) (isa95.Changes, error) {
		return e.read(rc, key, u)
	})
	if err != nil {
		return err
	}
	err = stepVoid(ctx, "write", func(rc restate.RunContext) error {
		return e.service.Write(rc, changes)
	})
	if err != nil {
		return err
	}
	for _, r := range changes.Readings {
		ctx.Log().InfoContext(ctx, "reading set", "equipment", changes.Equipment, "reading", r.Name, "old", r.Old, "new", r.New)
	}
	// A one-way send, so the machine's next update doesn't wait for the handler.
	if m := changes.Match; m != nil {
		ctx.Log().InfoContext(ctx, "rule matched", "equipment", m.Event.Equipment, "jobOrder", m.Event.JobOrder, "handler", m.Handler)
		restate.ObjectSend(ctx, "Machine", m.Event.Equipment, m.Handler).Send(m.Event)
	}
	return nil
}

// read checks u against its key and the graph. An update that can never be
// recorded becomes a terminal error, so Restate gives up on it and goes on to
// the machine's next one. Any other error is left for Restate to retry.
func (e *Equipment) read(ctx context.Context, key string, u messages.Update) (isa95.Changes, error) {
	var changes isa95.Changes
	var err error
	if key != u.Equipment {
		err = fmt.Errorf("%w: message key %q doesn't match equipment %q", isa95.ErrBadUpdate, key, u.Equipment)
	} else {
		changes, err = e.service.Read(ctx, u)
	}
	if errors.Is(err, isa95.ErrBadUpdate) {
		slog.WarnContext(ctx, "update refused", "key", key, "err", err)
		return changes, restate.ToTerminalError(err, restate.WithErrorCode(http.StatusBadRequest))
	}
	return changes, err
}
