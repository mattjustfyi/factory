// Package factorystats is the hub's metrics about the factory: orders by state
// and jobs with a problem, read from the graph, and each job a machine
// finishes, with how long it took.
package factorystats

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/mattjustfyi/factory/internal/graph"
	"github.com/mattjustfyi/factory/internal/telemetry"
)

//go:embed state.graphql
var stateQuery string

// source labels the reads, so Dgraph's audit log shows where they came from.
const source = "hub-metrics"

// The problems a job can have, as the graph's JobProblem has them.
var problems = []string{"Late", "Stuck", "NotResponding"}

// Querier runs a GraphQL query. *graph.Client is one.
type Querier interface {
	Do(ctx context.Context, query string, vars map[string]any, out any) error
}

type count struct {
	Count int64 `json:"count"`
}

type state struct {
	Waiting, Running, Completed, Held count
	Machines                          []struct {
		ID string `json:"id"`
	}
	Open []struct {
		Problem   string `json:"problem"`
		Equipment *struct {
			ID string `json:"id"`
		} `json:"equipment"`
	}
}

// Watch reads the graph each time the metrics are sent. While the graph can't
// be read, these metrics are left out. Call it after telemetry.Setup.
func Watch(g Querier) error {
	meter := telemetry.Meter()
	orders, err1 := meter.Int64ObservableGauge("factory.orders")
	jobs, err2 := meter.Int64ObservableGauge("factory.jobs.problem")
	_, finished, err3 := jobMetrics()
	if err := errors.Join(err1, err2, err3); err != nil {
		return fmt.Errorf("factory stats: %w", err)
	}
	_, err := meter.RegisterCallback(func(ctx context.Context, o metric.Observer) error {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		var s state
		if err := g.Do(graph.WithSource(ctx, source), stateQuery, nil, &s); err != nil {
			// Not returned: an error here would stop all the hub's metrics
			// being sent, and it would look down.
			slog.Warn("factory stats not read", "err", err)
			return nil
		}
		for name, c := range map[string]count{
			"Waiting": s.Waiting, "Running": s.Running, "Completed": s.Completed, "Held": s.Held,
		} {
			o.ObserveInt64(orders, c.Count, metric.WithAttributes(attribute.String("state", name)))
		}

		type key struct{ machine, problem string }
		found := map[key]int64{}
		// Every machine and problem is reported, as 0 when all is well, so
		// that an alert clears rather than losing its numbers.
		for _, m := range s.Machines {
			for _, p := range problems {
				found[key{m.ID, p}] = 0
			}
			// Starts each machine's count at 0, so its first job is counted.
			finished.Add(ctx, 0, machine(m.ID))
		}
		for _, j := range s.Open {
			if j.Equipment != nil && j.Problem != "" {
				found[key{j.Equipment.ID, j.Problem}]++
			}
		}
		for k, n := range found {
			o.ObserveInt64(jobs, n, metric.WithAttributes(
				attribute.String("equipment", k.machine), attribute.String("problem", k.problem)))
		}
		return nil
	}, orders, jobs)
	return err
}

func machine(id string) metric.MeasurementOption {
	return metric.WithAttributeSet(attribute.NewSet(attribute.String("equipment", id)))
}

func jobMetrics() (metric.Float64Histogram, metric.Int64Counter, error) {
	duration, err1 := telemetry.Meter().Float64Histogram("factory.job.duration", metric.WithUnit("s"),
		metric.WithExplicitBucketBoundaries(1, 5, 10, 20, 30, 45, 60, 90, 120, 300))
	finished, err2 := telemetry.Meter().Int64Counter("factory.jobs.finished")
	return duration, finished, errors.Join(err1, err2)
}

// JobFinished counts a job a machine has finished, and how long it took by the
// machine's own times, if it gave both.
func JobFinished(ctx context.Context, equipment string, started, ended time.Time) {
	duration, finished, err := jobMetrics()
	if err != nil {
		return
	}
	finished.Add(ctx, 1, machine(equipment))
	if !started.IsZero() && ended.After(started) {
		duration.Record(ctx, ended.Sub(started).Seconds(), machine(equipment))
	}
}
