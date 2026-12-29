// Package graph is a tiny GraphQL client for Dgraph: it signs in, posts a query
// with its variables and decodes the result or its errors. The factory's own code
// sends fixed queries, never ones from the browser. The chatbot
// (internal/chat) also sends ones that Claude writes.
package graph

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"

	"github.com/mattjustfyi/factory/internal/telemetry"
)

// maxResponse caps how much of a response is read, so a runaway query can't
// use up the pod's memory.
const maxResponse = 8 << 20

// tokenLife is how long a token is used before signing in again. Dgraph's last
// 6 hours.
const tokenLife = 5 * time.Hour

// Client posts GraphQL requests to one Dgraph server, as one of its users.
type Client struct {
	url      string
	user     string
	password string
	http     *http.Client
	now      func() time.Time

	mu       sync.Mutex // held while signing in, so it's done once
	token    string
	signedIn time.Time
}

// New returns a client for the Dgraph server at baseURL, such as
// http://dgraph:8080, that signs in as user. It signs in when it's first used,
// so Dgraph doesn't have to be up yet.
func New(baseURL, user, password string) *Client {
	return &Client{
		url:      strings.TrimRight(baseURL, "/"),
		user:     user,
		password: password,
		http:     &http.Client{Timeout: 10 * time.Second},
		now:      time.Now,
	}
}

// User is the Dgraph user the client signs in as.
func (c *Client) User() string { return c.user }

// SourceHeader carries a source from the web app, through Restate, to the hub.
const SourceHeader = "Factory-Source"

type sourceKey struct{}

// WithSource labels the requests made with ctx with where they came from, such
// as page-erp. Dgraph ignores the label, but writes it to its audit log.
func WithSource(ctx context.Context, source string) context.Context {
	return context.WithValue(ctx, sourceKey{}, source)
}

// Error is one error from a GraphQL response.
type Error struct {
	Message string `json:"message"`
}

// Errors are the errors a GraphQL response returned.
type Errors []Error

func (e Errors) Error() string {
	msgs := make([]string, len(e))
	for i, err := range e {
		msgs[i] = err.Message
	}
	return "graphql: " + strings.Join(msgs, "; ")
}

// Dgraph's own wording, so check these when upgrading Dgraph.
const (
	// The user isn't allowed to change something. The names of the fields follow.
	msgRefused = "PermissionDenied"
	// The token has expired, or was signed with another key.
	msgBadToken = "unable to determine the namespace from the supplied access token"
)

// Refused reports whether err is Dgraph refusing something its user isn't
// allowed to do.
func Refused(err error) bool { return hasMessage(err, msgRefused) }

func hasMessage(err error, text string) bool {
	var errs Errors
	return errors.As(err, &errs) && strings.Contains(errs.Error(), text)
}

const loginMutation = `mutation ($user: String!, $password: String!) {
  login(userId: $user, password: $password) { response { accessJWT } }
}`

// signIn returns a token, getting a new one if there's none, it's old, or it's
// the refused one.
func (c *Client) signIn(ctx context.Context, refused string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.token != "" && c.token != refused && c.now().Sub(c.signedIn) < tokenLife {
		return c.token, nil
	}
	var data struct {
		Login struct {
			Response struct {
				AccessJWT string `json:"accessJWT"`
			} `json:"response"`
		} `json:"login"`
	}
	at := c.now()
	vars := map[string]any{"user": c.user, "password": c.password}
	if err := c.post(ctx, "/admin", "", loginMutation, vars, &data); err != nil {
		return "", fmt.Errorf("sign in to Dgraph as %s: %w", c.user, err)
	}
	c.token, c.signedIn = data.Login.Response.AccessJWT, at
	return c.token, nil
}

// Do runs query with vars (which may be nil) and decodes the response's data
// into out. If the response has any errors, Do returns them as Errors and
// leaves out alone, even when some data came back.
//
// If Dgraph refuses the token, Do signs in again and has one more try. Nothing
// ran the first time, so that's safe for a mutation too.
//
// Inside a trace, it's a span with the query but not its variables. Dgraph
// answers 200 even when a query fails, so the span goes by the error here. The
// sign-in is part of it, but only its errors show.
func (c *Client) Do(ctx context.Context, query string, vars map[string]any, out any) error {
	return c.do(ctx, "/graphql", query, vars, out)
}

// DQL is Do for a query in Dgraph's own language, which can ask for a node's uid.
func (c *Client) DQL(ctx context.Context, query string, out any) error {
	return c.do(ctx, "/query", query, nil, out)
}

func (c *Client) do(ctx context.Context, path, query string, vars map[string]any, out any) (err error) {
	source, _ := ctx.Value(sourceKey{}).(string)
	ctx, end := telemetry.Start(ctx, "Dgraph",
		attribute.String("db.system.name", "dgraph"),
		attribute.String("db.query.text", query),
		attribute.String("factory.user", c.user),
		attribute.String("factory.source", source))
	defer func() { end(err) }()

	token, err := c.signIn(ctx, "")
	if err != nil {
		return err
	}
	err = c.post(ctx, path, token, query, vars, out)
	if !hasMessage(err, msgBadToken) {
		return err
	}
	if token, err = c.signIn(ctx, token); err != nil {
		return err
	}
	return c.post(ctx, path, token, query, vars, out)
}

// post sends one request to path, with a token unless it's empty.
func (c *Client) post(ctx context.Context, path, token, query string, vars map[string]any, out any) error {
	var extensions map[string]string
	if source, _ := ctx.Value(sourceKey{}).(string); source != "" {
		extensions = map[string]string{"source": source}
	}
	// The audit log keeps only the first 4,096 characters of a request, so the
	// label goes first.
	body, err := json.Marshal(struct {
		Extensions map[string]string `json:"extensions,omitempty"`
		Query      string            `json:"query"`
		Variables  map[string]any    `json:"variables,omitempty"`
	}{extensions, query, vars})
	if err != nil {
		return fmt.Errorf("graphql: encode request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url+path, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("graphql: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("X-Dgraph-AccessToken", token)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("graphql: %w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil {
		return fmt.Errorf("graphql: read response: %w", err)
	}
	if len(raw) > maxResponse {
		return fmt.Errorf("graphql: response larger than %d bytes", maxResponse)
	}

	var result struct {
		Data   json.RawMessage `json:"data"`
		Errors Errors          `json:"errors"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return fmt.Errorf("graphql: %s: decode response: %w", resp.Status, err)
	}
	if len(result.Errors) > 0 {
		return result.Errors
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("graphql: %s", resp.Status)
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(result.Data, out); err != nil {
		return fmt.Errorf("graphql: decode data: %w", err)
	}
	return nil
}
