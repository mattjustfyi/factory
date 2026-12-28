// Package graph is a tiny GraphQL client for Dgraph: it posts a query with
// its variables and decodes the result or its errors. The factory's own code
// sends fixed queries, never ones from the browser. The chatbot
// (internal/chat) also sends ones that Claude writes.
package graph

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// maxResponse caps how much of a response is read, so a runaway query can't
// use up the pod's memory.
const maxResponse = 8 << 20

// Client posts GraphQL requests to one Dgraph server.
type Client struct {
	url  string
	http *http.Client
}

// New returns a client for the Dgraph server at baseURL, such as
// http://dgraph:8080. Requests go to its /graphql endpoint.
func New(baseURL string) *Client {
	return &Client{
		url:  strings.TrimRight(baseURL, "/") + "/graphql",
		http: &http.Client{Timeout: 10 * time.Second},
	}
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

// Do runs query with vars (which may be nil) and decodes the response's data
// into out. If the response has any errors, Do returns them as Errors and
// leaves out alone, even when some data came back.
func (c *Client) Do(ctx context.Context, query string, vars map[string]any, out any) error {
	body, err := json.Marshal(struct {
		Query     string         `json:"query"`
		Variables map[string]any `json:"variables,omitempty"`
	}{query, vars})
	if err != nil {
		return fmt.Errorf("graphql: encode request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("graphql: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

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
