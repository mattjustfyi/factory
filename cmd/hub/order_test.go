package main

import (
	"context"
	"errors"
	"testing"

	restate "github.com/restatedev/sdk-go"

	"github.com/mattjustfyi/factory/internal/workflows"
)

func TestOrderReadErrors(t *testing.T) {
	down := errors.New("connection refused")
	for _, tt := range []struct {
		name     string
		quantity int
		terminal bool
	}{
		{name: "bad quantity", quantity: 0, terminal: true},
		{name: "graph down", quantity: 1000},
	} {
		t.Run(tt.name, func(t *testing.T) {
			o := &Order{service: workflows.New(fakeGraph{err: down})}
			_, err := o.read(context.Background(), "order-1", StartRequest{Quantity: tt.quantity})
			if err == nil {
				t.Fatal("no error")
			}
			if got := restate.IsTerminalError(err); got != tt.terminal {
				t.Errorf("terminal = %v, want %v (err = %v)", got, tt.terminal, err)
			}
		})
	}
}
