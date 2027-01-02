// Command webapp serves the factory's pages, one for each tab, and the
// addresses they call.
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

	"github.com/mattjustfyi/factory/internal/chat"
	"github.com/mattjustfyi/factory/internal/graph"
	"github.com/mattjustfyi/factory/internal/telemetry"
	"github.com/mattjustfyi/factory/internal/web/erp"
	"github.com/mattjustfyi/factory/internal/web/factoryfloor"
	"github.com/mattjustfyi/factory/internal/web/factoryview"
	"github.com/mattjustfyi/factory/internal/web/floor"
	"github.com/mattjustfyi/factory/internal/web/history"
	"github.com/mattjustfyi/factory/internal/web/hub"
	"github.com/mattjustfyi/factory/internal/web/tabs"
)

func main() {
	stopTelemetry, err := telemetry.Setup(context.Background(), "webapp")
	if err != nil {
		slog.Error("telemetry", "err", err)
		os.Exit(1)
	}

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	dgraphURL := os.Getenv("DGRAPH_URL")
	if dgraphURL == "" {
		dgraphURL = "http://dgraph:8080"
	}
	// Each part of the page is its own Dgraph user (scripts/graph-users.sh).
	dgraph := func(user, passwordEnv string) *graph.Client {
		return graph.New(dgraphURL, user, os.Getenv(passwordEnv))
	}
	restateURL := os.Getenv("RESTATE_URL")
	if restateURL == "" {
		restateURL = "http://restate:8080"
	}
	auditURL := os.Getenv("AUDIT_URL")
	if auditURL == "" {
		auditURL = "http://audit:8080"
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Write([]byte("ok\n"))
	})
	// Both tabs' refreshes only read, so they share a user. They aren't traced,
	// as the page keeps asking for them by itself.
	pageState := dgraph("page-state", "PAGE_STATE_PASSWORD")
	mux.Handle("GET /api/state", hub.StateHandler(pageState))
	mux.Handle("GET /api/factory-view/state", factoryview.StateHandler(pageState))
	mux.Handle("GET /api/factory-view/batches/{id}/trace", factoryview.TraceHandler(pageState))
	mux.Handle("GET /api/factory-view/lots/{id}/made-from", factoryview.MadeFromHandler(pageState))
	// The factory floor asks the machines themselves. It refreshes too, so it
	// isn't traced either.
	mux.Handle("GET /api/factory-floor/machines", factoryfloor.Handler())
	traced := func(pattern string, h http.Handler) { mux.Handle(pattern, telemetry.Handle(pattern, h)) }
	traced("POST /api/erp/orders", erp.New(restateURL, dgraph("page-erp", "PAGE_ERP_PASSWORD")).Handler())
	traced("POST /api/floor/jobs/{id}/send-again", floor.New(restateURL, dgraph("page-floor", "PAGE_FLOOR_PASSWORD")).Handler())
	traced("POST /api/chat", chat.New(map[string]chat.Querier{
		"Viewer":     dgraph("chat-viewer", "CHAT_VIEWER_PASSWORD"),
		"Supervisor": dgraph("chat-supervisor", "CHAT_SUPERVISOR_PASSWORD"),
	}, history.NewQuerier(auditURL), os.Getenv("ANTHROPIC_API_KEY"), os.Getenv("CHAT_MODEL")).Handler())
	mux.Handle("GET /api/audit/history", history.Handler(auditURL, "/history"))
	mux.Handle("GET /api/audit/lots", history.Handler(auditURL, "/lots"))
	mux.Handle("GET /", tabs.Handler())

	srv := &http.Server{
		Addr:              ":" + port,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	// Stop on SIGTERM (Kubernetes) or Ctrl-C, letting requests in flight finish.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()

	go func() {
		slog.Info("listening", "addr", srv.Addr, "dgraph", dgraphURL, "restate", restateURL)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("server stopped", "err", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	slog.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	stopErr := srv.Shutdown(shutdownCtx)
	flushCtx, cancelFlush := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancelFlush()
	if err := stopTelemetry(flushCtx); err != nil {
		slog.Warn("telemetry not all sent", "err", err)
	}
	if stopErr != nil {
		slog.Error("shutdown", "err", stopErr)
		os.Exit(1)
	}
}
