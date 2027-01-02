// Command audit is the audit service. It copies every change that Dgraph sends
// to Redpanda into PostgreSQL, and answers the web app's questions about what
// happened to an order, batch, lot or machine. It also runs the chat's own
// queries, as a database user that can only read. If it stops, the factory carries
// on, and it catches up afterwards.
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

	"github.com/mattjustfyi/factory/internal/audit"
	"github.com/mattjustfyi/factory/internal/graph"
)

func env(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

func fatal(msg string, err error) {
	slog.Error(msg, "err", err)
	os.Exit(1)
}

func main() {
	// Stop on SIGTERM (Kubernetes) or Ctrl-C.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()

	// The password comes from PGPASSWORD, which the library reads itself.
	store, err := audit.Open(ctx, env("DATABASE_URL", "postgres://audit_service@postgres:5432/audit?connect_timeout=5"))
	if err != nil {
		fatal("database", err)
	}
	defer store.Close()

	reader, err := audit.NewReader(env("READER_DATABASE_URL", "postgres://audit_reader@postgres:5432/audit?connect_timeout=5"),
		os.Getenv("AUDIT_READER_PASSWORD"))
	if err != nil {
		fatal("database", err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok\n")) })
	mux.Handle("GET /history", store.Handler())
	mux.Handle("GET /lots", store.Lots())
	mux.Handle("POST /query", reader.Handler())
	srv := &http.Server{Addr: ":" + env("PORT", "8080"), Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		slog.Info("listening", "addr", srv.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			fatal("server stopped", err)
		}
	}()

	dgraph := graph.New(env("DGRAPH_URL", "http://dgraph:8080"), "audit", os.Getenv("DGRAPH_PASSWORD"))
	if err := audit.Copy(ctx, env("REDPANDA_BROKER", "redpanda:9092"), dgraph, store); err != nil {
		fatal("copy changes", err)
	}

	slog.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		slog.Error("shutdown", "err", err)
	}
}
