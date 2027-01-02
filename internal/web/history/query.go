package history

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// maxAnswer is more than the audit service ever sends.
const maxAnswer = 2 << 20

// Querier runs the chat's SQL on the audit service.
type Querier struct {
	url    string
	client *http.Client
}

// NewQuerier returns a Querier for the audit service at auditURL.
func NewQuerier(auditURL string) *Querier {
	return &Querier{strings.TrimSuffix(auditURL, "/") + "/query", &http.Client{Timeout: timeout}}
}

// refused is an error for a query that tried to do more than read.
type refused string

func (e refused) Error() string { return string(e) }
func (refused) Refused() bool   { return true }

// Query returns the rows of one SELECT as JSON. The error says what's wrong
// with the query, and has a Refused method if it wasn't allowed.
func (q *Querier) Query(ctx context.Context, sql string) (json.RawMessage, error) {
	body, err := json.Marshal(map[string]string{"sql": sql})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, q.url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := q.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("couldn't reach the audit service: %w", err)
	}
	defer res.Body.Close()
	answer, err := io.ReadAll(io.LimitReader(res.Body, maxAnswer))
	if err != nil {
		return nil, fmt.Errorf("couldn't read the audit service's answer: %w", err)
	}
	message := strings.TrimSpace(string(answer))
	switch res.StatusCode {
	case http.StatusOK:
		return answer, nil
	case http.StatusForbidden:
		return nil, refused(message)
	}
	return nil, errors.New(message)
}
