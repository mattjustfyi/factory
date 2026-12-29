// Command hub is the data hub's Go program. Restate calls it with each machine
// update, which the mini ISA-95 service records in the graph, and with each new
// order, which start order checks and splits. Start what's next then sends
// each machine its jobs. The stuck job check, an add-on, looks at each job
// that has been sent until it finishes.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	restate "github.com/restatedev/sdk-go"
	"github.com/restatedev/sdk-go/server"

	"github.com/mattjustfyi/factory/internal/dispatch"
	"github.com/mattjustfyi/factory/internal/factorystats"
	"github.com/mattjustfyi/factory/internal/graph"
	"github.com/mattjustfyi/factory/internal/isa95"
	"github.com/mattjustfyi/factory/internal/jobcheck"
	"github.com/mattjustfyi/factory/internal/telemetry"
	"github.com/mattjustfyi/factory/internal/workflows"
)

func env(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

func fatal(msg string, args ...any) {
	slog.Error(msg, args...)
	os.Exit(1)
}

// querier is what both halves need of the graph.
type querier interface {
	Do(ctx context.Context, query string, vars map[string]any, out any) error
}

// newServer serves the hub's Restate handlers, and /health, which the SDK
// answers. Restate speaks unencrypted HTTP/2 and Kubernetes' health checks
// HTTP/1.1, so it takes both; the SDK's own Start only takes the first.
func newServer(addr string, g querier) (*http.Server, error) {
	handler, err := server.NewRestate().
		Bind(restate.Reflect(&Equipment{service: isa95.New(g)})).
		Bind(restate.Reflect(&Order{service: workflows.New(g)})).
		Bind(restate.Reflect(&Machine{service: workflows.New(g), sender: dispatch.New()})).
		Bind(restate.Reflect(&JobCheck{service: jobcheck.New(g, dispatch.New())})).
		Handler()
	if err != nil {
		return nil, err
	}
	var protocols http.Protocols
	protocols.SetHTTP1(true)
	protocols.SetUnencryptedHTTP2(true)
	// No read or write timeout: Restate keeps a request open while it runs.
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		Protocols:         &protocols,
		ReadHeaderTimeout: 5 * time.Second,
	}, nil
}

func main() {
	port := env("PORT", "9080")
	dgraphURL := env("DGRAPH_URL", "http://dgraph:8080")

	// Before newServer, which takes a copy of the logger.
	stopTelemetry, err := telemetry.Setup(context.Background(), "hub")
	if err != nil {
		fatal("telemetry", "err", err)
	}
	g := graph.New(dgraphURL, "hub", os.Getenv("DGRAPH_PASSWORD"))
	if err := factorystats.Watch(g); err != nil {
		fatal("factory stats", "err", err)
	}
	srv, err := newServer(":"+port, g)
	if err != nil {
		fatal("restate", "err", err)
	}

	// Stop on SIGTERM (Kubernetes) or Ctrl-C, letting requests in flight finish.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()

	go func() {
		slog.Info("listening", "addr", srv.Addr, "dgraph", dgraphURL)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			fatal("server stopped", "err", err)
		}
	}()

	<-ctx.Done()
	slog.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		slog.Error("shutdown", "err", err)
	}
	flushCtx, cancelFlush := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancelFlush()
	if err := stopTelemetry(flushCtx); err != nil {
		slog.Warn("telemetry not all sent", "err", err)
	}
}
