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
	"github.com/mattjustfyi/factory/internal/web/erp"
	"github.com/mattjustfyi/factory/internal/web/factoryview"
	"github.com/mattjustfyi/factory/internal/web/floor"
	"github.com/mattjustfyi/factory/internal/web/hub"
	"github.com/mattjustfyi/factory/internal/web/tabs"
)

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	dgraphURL := os.Getenv("DGRAPH_URL")
	if dgraphURL == "" {
		dgraphURL = "http://dgraph:8080"
	}
	dgraph := graph.New(dgraphURL)
	restateURL := os.Getenv("RESTATE_URL")
	if restateURL == "" {
		restateURL = "http://restate:8080"
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Write([]byte("ok\n"))
	})
	mux.Handle("GET /api/state", hub.StateHandler(dgraph))
	mux.Handle("POST /api/erp/orders", erp.New(restateURL, dgraph).Handler())
	mux.Handle("POST /api/floor/jobs/{id}/send-again", floor.New(restateURL, dgraph).Handler())
	mux.Handle("POST /api/chat", chat.New(dgraph, os.Getenv("ANTHROPIC_API_KEY"), os.Getenv("CHAT_MODEL")).Handler())
	mux.Handle("GET /api/factory-view/state", factoryview.StateHandler(dgraph))
	mux.Handle("GET /api/factory-view/batches/{id}/trace", factoryview.TraceHandler(dgraph))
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
	if err := srv.Shutdown(shutdownCtx); err != nil {
		slog.Error("shutdown", "err", err)
		os.Exit(1)
	}
}
