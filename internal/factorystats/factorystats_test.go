package factorystats

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

type fakeGraph struct {
	data string
	err  error
}

func (f *fakeGraph) Do(_ context.Context, _ string, _ map[string]any, out any) error {
	if f.err != nil {
		return f.err
	}
	return json.Unmarshal([]byte(f.data), out)
}

// collect returns every number reported, by metric name and attributes.
func collect(t *testing.T, r sdkmetric.Reader) (map[string]float64, error) {
	t.Helper()
	var rm metricdata.ResourceMetrics
	err := r.Collect(context.Background(), &rm)
	got := map[string]float64{}
	name := func(metric string, set attribute.Set) string {
		return metric + " " + set.Encoded(attribute.DefaultEncoder())
	}
	for _, scope := range rm.ScopeMetrics {
		for _, m := range scope.Metrics {
			switch data := m.Data.(type) {
			case metricdata.Gauge[int64]:
				for _, p := range data.DataPoints {
					got[name(m.Name, p.Attributes)] = float64(p.Value)
				}
			case metricdata.Sum[int64]:
				for _, p := range data.DataPoints {
					got[name(m.Name, p.Attributes)] = float64(p.Value)
				}
			case metricdata.Histogram[float64]:
				for _, p := range data.DataPoints {
					got[name(m.Name, p.Attributes)] = p.Sum
				}
			}
		}
	}
	return got, err
}

func reader(t *testing.T) sdkmetric.Reader {
	t.Helper()
	before := otel.GetMeterProvider()
	t.Cleanup(func() { otel.SetMeterProvider(before) })
	r := sdkmetric.NewManualReader()
	otel.SetMeterProvider(sdkmetric.NewMeterProvider(sdkmetric.WithReader(r)))
	return r
}

func TestWatch(t *testing.T) {
	r := reader(t)
	g := &fakeGraph{data: `{
		"waiting": {"count": 2}, "running": {"count": 1}, "completed": {"count": 5}, "held": {"count": 0},
		"machines": [{"id": "mixer-1"}, {"id": "oven-1"}],
		"open": [
			{"problem": "Stuck", "equipment": {"id": "mixer-1"}},
			{"problem": null, "equipment": {"id": "oven-1"}},
			{"problem": null, "equipment": null}
		]
	}`}
	if err := Watch(g); err != nil {
		t.Fatal(err)
	}
	got, err := collect(t, r)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]float64{
		"factory.orders state=Waiting":                         2,
		"factory.orders state=Completed":                       5,
		"factory.orders state=Held":                            0,
		"factory.jobs.problem equipment=mixer-1,problem=Stuck": 1,
		"factory.jobs.problem equipment=oven-1,problem=Stuck":  0,
		"factory.jobs.finished equipment=oven-1":               0,
	} {
		if v, ok := got[name]; !ok || v != want {
			t.Errorf("%s = %v (reported %v), want %v", name, v, ok, want)
		}
	}
}

// While the graph is down, its numbers are left out rather than reported as 0.
// The read's error mustn't reach the reader, which would then send nothing.
func TestWatchGraphDown(t *testing.T) {
	r := reader(t)
	if err := Watch(&fakeGraph{err: errors.New("down")}); err != nil {
		t.Fatal(err)
	}
	got, err := collect(t, r)
	if err != nil {
		t.Errorf("collect: %v, want no error", err)
	}
	if len(got) != 0 {
		t.Errorf("reported %v, want nothing", got)
	}
}

func TestJobFinished(t *testing.T) {
	r := reader(t)
	start := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	JobFinished(context.Background(), "mixer-1", start, start.Add(20*time.Second))
	// No start time: counted, but not timed.
	JobFinished(context.Background(), "mixer-1", time.Time{}, start)
	got, err := collect(t, r)
	if err != nil {
		t.Fatal(err)
	}
	if n := got["factory.jobs.finished equipment=mixer-1"]; n != 2 {
		t.Errorf("finished = %v, want 2", n)
	}
	if s := got["factory.job.duration equipment=mixer-1"]; s != 20 {
		t.Errorf("seconds = %v, want 20", s)
	}
}
