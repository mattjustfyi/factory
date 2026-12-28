// Package floor is the shop floor section of the page: the Send job again
// button, for a job its machine has lost. The web app only checks the job is
// marked stuck and passes the press to Restate; the data hub sends the job.
package floor

import (
	"context"
	_ "embed"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/mattjustfyi/factory/internal/graph"
	"github.com/mattjustfyi/factory/internal/telemetry"
)

//go:embed stuck.graphql
var problemQuery string

// stuck is the graph's mark on a job its machine has lost.
const stuck = "Stuck"

// jobID is what a job's ID looks like: its order's ID, the batch and the step.
// The one in the button's address comes from the public.
var jobID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}-batch-[0-9]{2,}-(mix|bake)$`)

// source labels the press, so Dgraph's audit log shows it came from here.
const source = "page-floor"

// sendTimeout is how long the button waits for Restate to answer.
const sendTimeout = 5 * time.Second

// Querier runs a GraphQL query. *graph.Client is one.
type Querier interface {
	Do(ctx context.Context, query string, vars map[string]any, out any) error
}

// Floor passes the shop floor's button presses to Restate.
type Floor struct {
	graph   Querier
	restate string
	client  *http.Client
}

// New returns a Floor that reads jobs from graph and sends to Restate at
// restateURL, such as http://restate:8080.
func New(restateURL string, graph Querier) *Floor {
	return &Floor{
		graph:   graph,
		restate: strings.TrimSuffix(restateURL, "/"),
		client:  &http.Client{Timeout: sendTimeout},
	}
}

// stuckJob returns the job's ID as the graph has it, or "" if the graph has no
// such job marked stuck.
func (f *Floor) stuckJob(ctx context.Context, id string) (string, error) {
	var data struct {
		Job *struct {
			ID      string `json:"id"`
			Problem string `json:"problem"`
		} `json:"getJobOrder"`
	}
	if err := f.graph.Do(ctx, problemQuery, map[string]any{"job": id}, &data); err != nil {
		return "", err
	}
	if data.Job == nil || data.Job.Problem != stuck {
		return "", nil
	}
	return data.Job.ID, nil
}

// sendAgain asks the data hub to send the job again, without waiting for it
// to. It tries once, and with no idempotency key: Restate would remember one,
// and could ignore a later press for the same job.
func (f *Floor) sendAgain(ctx context.Context, id string) (err error) {
	ctx, end := telemetry.Start(ctx, "send press to Restate")
	defer func() { end(err) }()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		f.restate+"/restate/send/JobCheck/"+id+"/SendAgain", nil)
	if err != nil {
		return err
	}
	req.Header.Set(graph.SourceHeader, source)
	telemetry.Inject(ctx, req.Header)
	res, err := f.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		body, _ := io.ReadAll(io.LimitReader(res.Body, 1024))
		return fmt.Errorf("Restate answered %s: %s", res.Status, body)
	}
	return nil
}

// Handler serves POST /api/floor/jobs/{id}/send-again: the Send job again
// button. It answers 202 once Restate has the press, and 409 if the job isn't
// marked stuck: the address can be called when no button is showing.
func (f *Floor) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !jobID.MatchString(id) {
			http.Error(w, "not a job ID", http.StatusBadRequest)
			return
		}
		ctx := telemetry.WithJob(r.Context(), id)
		// The detail of a failure goes to the log, not to the public page.
		job, err := f.stuckJob(ctx, id)
		if err != nil {
			slog.ErrorContext(ctx, "read job", "id", id, "err", err)
			http.Error(w, "couldn't read the graph", http.StatusBadGateway)
			return
		}
		if job == "" {
			http.Error(w, "job isn't stuck", http.StatusConflict)
			return
		}
		if err := f.sendAgain(ctx, job); err != nil {
			slog.ErrorContext(ctx, "send job again", "id", job, "err", err)
			http.Error(w, "couldn't send the job", http.StatusBadGateway)
			return
		}
		slog.InfoContext(ctx, "asked to send job again", "id", job)
		w.WriteHeader(http.StatusAccepted)
	})
}
