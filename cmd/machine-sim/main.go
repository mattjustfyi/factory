// Command machine-sim simulates one machine. POST /jobs starts a job: the
// machine reports running, waits JOB_SECONDS, then reports done, publishing
// each update to Redpanda keyed by its equipment ID. A second port, which
// can't start a job, tells the factory floor's page what the machine knows.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"regexp"
	"strconv"
	"syscall"
	"time"

	"github.com/mattjustfyi/factory/internal/sim"
)

var equipmentRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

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

func main() {
	equipment := os.Getenv("EQUIPMENT_ID")
	if !equipmentRE.MatchString(equipment) {
		fatal("EQUIPMENT_ID must be set, like mixer-1", "got", equipment)
	}
	seconds, err := strconv.ParseFloat(env("JOB_SECONDS", "5"), 64)
	if err != nil || !(seconds > 0 && seconds <= 3600) { // also rejects NaN
		fatal("JOB_SECONDS must be a number greater than 0 and at most 3600", "got", os.Getenv("JOB_SECONDS"))
	}
	port := env("PORT", "8080")
	brokers := env("KAFKA_BROKERS", "redpanda:9092")

	pub, err := sim.NewKafkaPublisher(brokers)
	if err != nil {
		fatal("kafka", "err", err)
	}
	machine := sim.New(sim.Config{
		Equipment: equipment,
		JobTime:   time.Duration(seconds * float64(time.Second)),
		Publisher: pub,
	})

	server := func(port string, h http.Handler) *http.Server {
		return &http.Server{
			Addr:              ":" + port,
			Handler:           h,
			ReadHeaderTimeout: 5 * time.Second,
			ReadTimeout:       10 * time.Second,
			WriteTimeout:      10 * time.Second,
			IdleTimeout:       60 * time.Second,
		}
	}
	// Port 8080 starts jobs, so the network policy lets only the hub reach it.
	// The panel's port lets the public web app look without that.
	srv := server(port, machine.Handler())
	panel := server(env("PANEL_PORT", "8081"), machine.PanelHandler())

	// Stop on SIGTERM (Kubernetes) or Ctrl-C, letting requests in flight finish.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()

	for _, s := range []*http.Server{srv, panel} {
		go func() {
			slog.Info("listening", "addr", s.Addr, "equipment", equipment, "brokers", brokers)
			if err := s.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				fatal("server stopped", "err", err)
			}
		}()
	}

	<-ctx.Done()
	slog.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, s := range []*http.Server{srv, panel} {
		if err := s.Shutdown(shutdownCtx); err != nil {
			slog.Error("shutdown", "addr", s.Addr, "err", err)
		}
	}
	machine.Close()
	pub.Close()
}
