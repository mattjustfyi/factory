package audit

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// newReader returns a Reader on the same database as s.
func newReader(t *testing.T, s *Store) *Reader {
	t.Helper()
	at := s.db.Config().ConnConfig
	r, err := NewReader(fmt.Sprintf("postgres://audit_reader@%s:%d/%s?sslmode=disable", at.Host, at.Port, at.Database), "test")
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// The view and the Audit tab work out the same changes from the same records.
func TestViewAgreesWithHistory(t *testing.T) {
	s := newStore(t)
	if err := s.addExisting(t.Context(), []record{{31, "MaterialLot", "o1-batch-01-flour"}}); err != nil {
		t.Fatal(err)
	}
	job(t, s)
	long := []string{
		event(3, 2, "set", "JobOrder.equipment", "uid", 9), note(3, 2, "JobOrder", "StartNext"),
		event(4, 2, "set", "JobOrder.problem", "string", "Stuck"), note(4, 2, "JobOrder", "Check"),
		event(5, 2, "set", "JobOrder.problem", "string", "Stuck"),
		event(6, 2, "del", "JobOrder.problem", "default", "_STAR_ALL"), note(6, 2, "JobOrder", "SendAgain"),
		event(7, 2, "del", "JobOrder.equipment", "uid", 9),
		// A link to a node with no name, and the other side of a link.
		event(8, 2, "set", "JobOrder.workRequest", "uid", 99), event(8, 99, "set", "WorkRequest.jobOrders", "uid", 2),
		// Already in the graph.
		event(9, 31, "set", "MaterialLot.id", "string", "o1-batch-01-flour"),
		event(9, 31, "set", "MaterialLot.quantity", "float", 450.5),
		event(10, 31, "set", "MaterialLot.quantity", "float", 400),
		// Values and notes that are awkward to read.
		event(11, 31, "set", "MaterialLot.unitOfMeasure", "string", "k\x00g \\u0000 \"é\""),
		event(11, 31, "set", "MaterialLot.changeNote", "string", "not a note"),
		event(12, 31, "set", "MaterialLot.status", "string", "Available"),
		event(12, 31, "set", "MaterialLot.changeNote", "string", `{"by":"Viewer","at":"now"}`),
		event(13, 2, "del", "JobOrder.id", "default", "_STAR_ALL"),
		event(13, 2, "del", "JobOrder.dispatchStatus", "default", "_STAR_ALL"),
	}
	send(t, s, long...)

	var want []string
	line := func(commit int64, at time.Time, by, record, field string, old, new *string, unknown bool) string {
		show := func(v *string) string {
			if v == nil {
				return "none"
			}
			// The view can't hold a zero byte.
			return strings.ReplaceAll(*v, "\x00", "")
		}
		return fmt.Sprintf("%d %s %s %s %s %s→%s %v", commit, at.UTC().Format(time.RFC3339), by, record, field, show(old), show(new), unknown)
	}
	h, err := s.History(t.Context(), Query{ID: "o1"})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range h.Commits {
		by := ""
		if c.Note != nil {
			by = c.Note.By
		}
		for _, r := range c.Records {
			if r.Created {
				want = append(want, line(c.Number, c.At, by, r.ID, "id", nil, &r.ID, false))
			}
			if r.Deleted {
				want = append(want, line(c.Number, c.At, by, r.ID, "id", &r.ID, nil, false))
			}
			for _, f := range r.Fields {
				want = append(want, line(c.Number, c.At, by, r.ID, f.Name, f.Old, f.New, f.OldUnknown))
			}
		}
	}

	db, err := pgx.ConnectConfig(t.Context(), newReader(t, s).config)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(t.Context())
	rows, err := db.Query(t.Context(), `SELECT commit, changed_at, coalesce(changed_by, ''), record_id, field, old_value, new_value, old_unknown
		FROM history WHERE record_id = 'o1' OR record_id LIKE 'o1-%'`)
	if err != nil {
		t.Fatal(err)
	}
	got, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (string, error) {
		var commit int64
		var at time.Time
		var by, record, field string
		var old, new *string
		var unknown bool
		err := r.Scan(&commit, &at, &by, &record, &field, &old, &new, &unknown)
		return line(commit, at, by, record, field, old, new, unknown), err
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(got)
	slices.Sort(want)
	if len(want) < 10 || !slices.Equal(got, want) {
		t.Errorf("view\n  %s\nhistory\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

// Every link that the Audit tab hides is one the view hides.
func TestViewHidesMirrorLinks(t *testing.T) {
	s := newStore(t)
	for i, field := range mirrorLinks {
		send(t, s, event(i+1, 1, "set", field, "uid", 2))
	}
	rows, err := newReader(t, s).Query(t.Context(), "SELECT record_type, field FROM history")
	if err != nil || len(rows) != 0 {
		t.Errorf("shown: %s, %v", rows, err)
	}
}

func TestQuery(t *testing.T) {
	s := newStore(t)
	job(t, s)
	send(t, s, `{"meta":{"commit_ts":3},"type":"drop","event":{"operation":"all","type":"","pred":""}}`)
	r := newReader(t, s)
	for sql, want := range map[string]string{
		"SELECT changed_by, record_id FROM history WHERE field = 'dispatchStatus';":                                                `[{"changed_by":"Start","record_id":"o1-batch-01-mix"}]`,
		"-- dropped\nWITH d AS (SELECT * FROM history WHERE field = 'dropped') SELECT service, record_id, new_value FROM d -- all": `[{"service":"unknown","record_id":null,"new_value":"all"}]`,
		"SELECT 1 AS n WHERE false": `[]`,
	} {
		rows, err := r.Query(t.Context(), sql)
		got, _ := json.Marshal(rows)
		if err != nil || string(got) != want {
			t.Errorf("%s: %s, %v, want %s", sql, got, err, want)
		}
	}

	for sql, refused := range map[string]bool{
		"DELETE FROM history":        true,
		"UPDATE changes SET uid = 1": true,
		"SELECT * FROM changes":      true,
		"SELECT * FROM names":        true,
		"SELECT 1) AS a; DELETE FROM changes; SELECT * FROM (SELECT 1": false,
		"SELECT 1; SELECT 2": false,
		"WITH d AS (DELETE FROM changes RETURNING *) SELECT * FROM d": false,
		"SELECT nothing FROM history":                                 false,
		"SELECT pg_sleep(60)":                                         false,
		"SELECT repeat('x', 1000000)":                                 false,
		"SELECT * FROM generate_series(1, 1001)":                      false,
	} {
		rows, err := r.Query(t.Context(), sql)
		var wrong *QueryError
		if !errors.As(err, &wrong) || wrong.Refused != refused {
			t.Errorf("%s: %s, %v, want a query error, refused %v", sql, rows, err, refused)
		}
	}
	var n int
	if err := s.db.QueryRow(t.Context(), "SELECT count(*) FROM changes").Scan(&n); err != nil || n != 9 {
		t.Errorf("%d records, %v, want 9", n, err)
	}

	rec := httptest.NewRecorder()
	r.Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/query", strings.NewReader(`{"sql":"DELETE FROM history"}`)))
	if rec.Code != 403 || !strings.Contains(rec.Body.String(), "refused") {
		t.Errorf("got %d %s", rec.Code, rec.Body)
	}
}

// The reader can't reach the tables even without the Reader's checks.
func TestReaderCanOnlyReadTheView(t *testing.T) {
	s := newStore(t)
	db, err := pgx.ConnectConfig(t.Context(), newReader(t, s).config)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(t.Context())
	for _, sql := range []string{"SELECT * FROM changes", "SELECT * FROM names", "DELETE FROM changes", "DELETE FROM history",
		"INSERT INTO names (uid, type, id, existed) VALUES (1, 'a', 'b', true)"} {
		if _, err := db.Exec(t.Context(), sql); err == nil {
			t.Errorf("%s: allowed", sql)
		}
	}
}
