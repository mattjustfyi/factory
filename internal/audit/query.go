package audit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// The limits on one query, as anyone who can use the chat can have one run.
const (
	queryTimeout = 5 * time.Second
	maxRows      = 1000
	maxResult    = 200_000 // bytes
	maxSQL       = 20_000  // bytes
	maxQueries   = 3       // at once
)

// Reader runs other people's queries on the audit trail, as a database user
// that can only read the view history (views.sql).
type Reader struct {
	config *pgx.ConnConfig
	slots  chan struct{}
}

// NewReader returns a Reader that signs in at url with password.
func NewReader(url, password string) (*Reader, error) {
	config, err := pgx.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("audit: %w", err)
	}
	config.Password = password
	// Sends one statement at a time: PostgreSQL refuses more.
	config.DefaultQueryExecMode = pgx.QueryExecModeExec
	return &Reader{config, make(chan struct{}, maxQueries)}, nil
}

// QueryError is what's wrong with a query, for whoever wrote it.
type QueryError struct {
	Message string
	// Refused is true if it tried to do more than read the view.
	Refused bool
}

func (e *QueryError) Error() string { return e.Message }

var startsReading = regexp.MustCompile(`(?is)^(?:\s|\(|--[^\n]*\n|/\*.*?\*/)*(?:select|with)\b`)

// Query runs one SELECT and returns its rows, each a JSON object.
func (r *Reader) Query(ctx context.Context, sql string) ([]json.RawMessage, error) {
	sql = strings.TrimSpace(strings.TrimRight(strings.TrimSpace(sql), ";"))
	if len(sql) > maxSQL {
		return nil, &QueryError{Message: "the query is too long"}
	}
	if !startsReading.MatchString(sql) {
		return nil, &QueryError{Message: "refused: only a SELECT is run, and nothing in the audit trail can be changed", Refused: true}
	}
	ctx, cancel := context.WithTimeout(ctx, 2*queryTimeout)
	defer cancel()
	select {
	case r.slots <- struct{}{}:
		defer func() { <-r.slots }()
	case <-ctx.Done():
		return nil, errors.New("audit: too many queries at once")
	}

	// A connection of its own, so nothing a query sets or locks outlasts it.
	db, err := pgx.ConnectConfig(ctx, r.config)
	if err != nil {
		return nil, fmt.Errorf("audit: %w", err)
	}
	defer db.Close(context.WithoutCancel(ctx))
	tx, err := db.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, fmt.Errorf("audit: %w", err)
	}
	defer tx.Rollback(context.WithoutCancel(ctx))
	if _, err := tx.Exec(ctx, fmt.Sprintf("SET LOCAL statement_timeout = %d", queryTimeout.Milliseconds())); err != nil {
		return nil, fmt.Errorf("audit: %w", err)
	}

	// PostgreSQL turns each row into JSON and cuts it off, so that a huge one
	// never gets here.
	rows, err := tx.Query(ctx, fmt.Sprintf("SELECT left(row_to_json(q)::text, %d) FROM (\n%s\n) AS q LIMIT %d",
		maxResult+1, sql, maxRows+1))
	if err != nil {
		return nil, queryError(err)
	}
	defer rows.Close()
	out, size := []json.RawMessage{}, 0
	for rows.Next() {
		var row string
		if err := rows.Scan(&row); err != nil {
			return nil, fmt.Errorf("audit: %w", err)
		}
		if size += len(row); size > maxResult || len(out) == maxRows {
			return nil, &QueryError{Message: fmt.Sprintf("the result is too big: the most is %d rows and %d bytes. Ask for fewer columns or rows, or count and group in the query", maxRows, maxResult)}
		}
		out = append(out, json.RawMessage(row))
	}
	if err := rows.Err(); err != nil {
		return nil, queryError(err)
	}
	return out, nil
}

// queryError is err as the query's writer should see it, if it's their fault.
func queryError(err error) error {
	var pg *pgconn.PgError
	if !errors.As(err, &pg) {
		return fmt.Errorf("audit: %w", err)
	}
	switch pg.Code {
	case "57014": // query_canceled, by the statement timeout
		return &QueryError{Message: fmt.Sprintf("the query took more than %s and was stopped. Ask about less", queryTimeout)}
	case "42501", "25006": // insufficient_privilege, read_only_sql_transaction
		return &QueryError{Message: "refused: " + pg.Message, Refused: true}
	}
	message := pg.Message
	if pg.Hint != "" {
		message += ". " + pg.Hint
	}
	return &QueryError{Message: message}
}

// Handler serves POST /query, for the web app's chat: {"sql": "SELECT …"},
// answered with {"rows": [...]}, or with what's wrong with it as plain text.
func (r *Reader) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var in struct {
			SQL string `json:"sql"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, req.Body, 8*maxSQL)).Decode(&in); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		rows, err := r.Query(req.Context(), in.SQL)
		var wrong *QueryError
		switch {
		case errors.As(err, &wrong):
			status := http.StatusBadRequest
			if wrong.Refused {
				status = http.StatusForbidden
			}
			http.Error(w, wrong.Message, status)
		case err != nil:
			slog.Error("query", "err", err)
			http.Error(w, "couldn't read the audit trail", http.StatusBadGateway)
		default:
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{"rows": rows})
		}
	})
}
