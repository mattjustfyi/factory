package audit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var start = time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)

// newStore returns a Store on a new database, signed in as the audit service's
// user. It needs a PostgreSQL to make the database in, with its owner's address
// in AUDIT_TEST_DATABASE_URL.
func newStore(t *testing.T) *Store {
	t.Helper()
	owner := os.Getenv("AUDIT_TEST_DATABASE_URL")
	if owner == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("AUDIT_TEST_DATABASE_URL isn't set")
		}
		t.Skip("AUDIT_TEST_DATABASE_URL isn't set")
	}
	ctx := context.Background()
	schema, err := os.ReadFile("../../deploy/k8s/base/audit/schema.sql")
	if err != nil {
		t.Fatal(err)
	}
	exec := func(at, sql string) {
		t.Helper()
		db, err := pgx.Connect(ctx, at)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close(ctx)
		if _, err := db.PgConn().Exec(ctx, sql).ReadAll(); err != nil {
			t.Fatal(err)
		}
	}
	at, err := url.Parse(owner)
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("audit_test_%d", time.Now().UnixNano())
	exec(owner, "CREATE DATABASE "+name)
	t.Cleanup(func() { exec(owner, "DROP DATABASE "+name+" WITH (FORCE)") })
	at.Path = "/" + name
	// A user belongs to the whole server, so an earlier test may have made it.
	const role = "CREATE ROLE audit_service LOGIN;"
	sql := strings.Replace(string(schema), role, "DO $$ BEGIN "+role+" EXCEPTION WHEN duplicate_object THEN END $$;", 1)
	exec(at.String(), sql+"ALTER ROLE audit_service PASSWORD 'test'")
	views, err := os.ReadFile("../../deploy/k8s/base/audit/views.sql")
	if err != nil {
		t.Fatal(err)
	}
	// Twice, as it's run again to update an existing database.
	exec(at.String(), string(views))
	exec(at.String(), string(views)+"ALTER ROLE audit_reader PASSWORD 'test'")
	at.User = url.UserPassword("audit_service", "test")
	s, err := Open(ctx, at.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

// event is one of Dgraph's messages: "set" or "del" of a field on a node.
func event(commit, uid int, operation, field, valueType string, value any) string {
	v, _ := json.Marshal(value)
	return fmt.Sprintf(`{"meta":{"commit_ts":%d},"type":"mutation","event":{"operation":%q,"uid":%d,"attr":%q,"value":%s,"value_type":%q}}`,
		commit, operation, uid, field, v, valueType)
}

func note(commit, uid int, recordType, by string) string {
	return event(commit, uid, "set", recordType+".changeNote", "string",
		fmt.Sprintf(`{"service":"hub","by":%q,"at":"2026-12-29T09:00:00.5Z"}`, by))
}

func send(t *testing.T, s *Store, messages ...string) {
	t.Helper()
	var changes []change
	for _, m := range messages {
		c, err := parse([]byte(m), start.Add(time.Duration(len(m))*time.Millisecond))
		if err != nil {
			t.Fatal(err)
		}
		changes = append(changes, c)
	}
	if err := s.add(t.Context(), changes); err != nil {
		t.Fatal(err)
	}
}

// lines is a history in short: by who, then each record's changes.
func lines(t *testing.T, s *Store, q Query) []string {
	t.Helper()
	h, err := s.History(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	if h == nil {
		return []string{"no record"}
	}
	var out []string
	for _, c := range h.Commits {
		by := "unknown"
		if c.Note != nil {
			by = c.Note.By
		}
		if c.Dropped != "" {
			out = append(out, by+": dropped "+c.Dropped)
		}
		for _, r := range c.Records {
			line := by + ": " + r.ID
			if r.Created {
				line += " created"
			}
			if r.Deleted {
				line += " deleted"
			}
			for _, f := range r.Fields {
				show := func(v *string, unknown bool) string {
					if unknown {
						return "?"
					} else if v == nil {
						return "none"
					}
					return *v
				}
				line += fmt.Sprintf(" %s:%s→%s", f.Name, show(f.Old, f.OldUnknown), show(f.New, false))
			}
			out = append(out, line)
		}
	}
	return out
}

func want(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("got\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

// job is an order with one job, and a machine, as Dgraph sends them.
func job(t *testing.T, s *Store) {
	send(t, s,
		event(1, 9, "set", "Equipment.id", "string", "mixer-1"),
		event(1, 8, "set", "Equipment.id", "string", "mixer-10"),
		// The ID can come after the node's other fields.
		event(2, 2, "set", "JobOrder.dispatchStatus", "string", "Waiting"),
		event(2, 1, "set", "OperationsRequest.workRequests", "uid", 2),
		event(2, 2, "set", "JobOrder.id", "string", "o1-batch-01-mix"),
		event(2, 1, "set", "OperationsRequest.id", "string", "o1"),
		note(2, 1, "OperationsRequest", "Start"),
		event(2, 3, "set", "OperationsRequest.id", "string", "o10"),
	)
}

func TestHistory(t *testing.T) {
	s := newStore(t)
	job(t, s)
	send(t, s,
		event(3, 2, "set", "JobOrder.equipment", "uid", 9), note(3, 2, "JobOrder", "StartNext"),
		event(4, 2, "set", "JobOrder.problem", "string", "Stuck"), note(4, 2, "JobOrder", "Check"),
		// Written again with nothing new, which isn't shown.
		event(5, 2, "set", "JobOrder.problem", "string", "Stuck"), note(5, 2, "JobOrder", "Check"),
		event(6, 2, "del", "JobOrder.problem", "default", "_STAR_ALL"), note(6, 2, "JobOrder", "SendAgain"),
		// By hand.
		event(7, 2, "set", "JobOrder.dispatchStatus", "string", "Completed"),
		event(8, 2, "del", "JobOrder.equipment", "uid", 9), note(8, 2, "JobOrder", "StartNext"),
	)
	after := []string{
		"StartNext: o1-batch-01-mix equipment:none→mixer-1",
		"Check: o1-batch-01-mix problem:none→Stuck",
		"SendAgain: o1-batch-01-mix problem:Stuck→none",
		"unknown: o1-batch-01-mix dispatchStatus:Waiting→Completed",
		"StartNext: o1-batch-01-mix equipment:mixer-1→none",
	}
	want(t, lines(t, s, Query{ID: "o1"}), append([]string{
		"Start: o1 created",
		"Start: o1-batch-01-mix created dispatchStatus:none→Waiting",
	}, after...)...)
	// A machine has the jobs it was given, and only its own.
	want(t, lines(t, s, Query{ID: "mixer-1"}), "unknown: mixer-1 created", after[0], after[4])
	want(t, lines(t, s, Query{ID: "mixer-10"}), "unknown: mixer-10 created")
	want(t, lines(t, s, Query{ID: "nothing"}), "no record")
	// An ID with a pattern in it is only an ID.
	want(t, lines(t, s, Query{ID: "o%"}), "no record")

	h, err := s.History(t.Context(), Query{ID: "o1"})
	if err != nil {
		t.Fatal(err)
	}
	if at := h.Commits[1].At; !at.Equal(time.Date(2026, 12, 29, 9, 0, 0, 5e8, time.UTC)) {
		t.Errorf("noted change at %v, want the note's time", at)
	}
	if at := h.Commits[4].At; at.Before(start) {
		t.Errorf("change with no note at %v, want when it arrived", at)
	}
	want(t, lines(t, s, Query{ID: "o1", From: start.Add(time.Hour)}))
}

func TestRepeatedEvents(t *testing.T) {
	s := newStore(t)
	job(t, s)
	before := lines(t, s, Query{ID: "o1"})
	job(t, s)
	want(t, lines(t, s, Query{ID: "o1"}), before...)
	var n int
	if err := s.db.QueryRow(t.Context(), "SELECT count(*) FROM changes").Scan(&n); err != nil || n != 8 {
		t.Errorf("%d records, %v, want 8", n, err)
	}
}

func TestDeleted(t *testing.T) {
	s := newStore(t)
	job(t, s)
	send(t, s,
		event(3, 2, "del", "JobOrder.id", "default", "_STAR_ALL"),
		event(3, 2, "del", "JobOrder.dispatchStatus", "default", "_STAR_ALL"),
		event(3, 2, "del", "JobOrder.quantity", "default", "_STAR_ALL"))
	want(t, lines(t, s, Query{ID: "o1-batch-01-mix"}),
		"Start: o1-batch-01-mix created dispatchStatus:none→Waiting",
		"unknown: o1-batch-01-mix deleted dispatchStatus:Waiting→none quantity:none→none")
}

func TestNewestLots(t *testing.T) {
	s := newStore(t)
	send(t, s,
		event(1, 40, "set", "MaterialLot.id", "string", "flour-lot-0001"),
		event(2, 41, "set", "MaterialLot.id", "string", "flour-lot-0002"),
		event(3, 42, "set", "MaterialLot.id", "string", "o1-batch-01-dough"),
		event(4, 43, "set", "MaterialLot.id", "string", "flour-lot-0001")) // again, after a reset
	rec := httptest.NewRecorder()
	s.Lots().ServeHTTP(rec, httptest.NewRequest("GET", "/lots", nil))
	if got := strings.TrimSpace(rec.Body.String()); got != `["flour-lot-0001","flour-lot-0002"]` {
		t.Errorf("got %d %s", rec.Code, got)
	}
}

func TestReset(t *testing.T) {
	s := newStore(t)
	job(t, s)
	send(t, s, `{"meta":{"commit_ts":3},"type":"drop","event":{"operation":"all","type":"","pred":""}}`,
		event(4, 20, "set", "Equipment.id", "string", "mixer-1"))
	want(t, lines(t, s, Query{ID: "mixer-1"}), "unknown: mixer-1 created", "unknown: dropped all", "unknown: mixer-1 created")
}

func TestReadingsAreHidden(t *testing.T) {
	s := newStore(t)
	job(t, s)
	send(t, s, event(3, 30, "set", "EquipmentProperty.id", "string", "mixer-1-state"),
		event(3, 30, "set", "EquipmentProperty.value", "string", "running"))
	want(t, lines(t, s, Query{ID: "mixer-1"}), "unknown: mixer-1 created")
	want(t, lines(t, s, Query{ID: "mixer-1", Readings: true}), "unknown: mixer-1 created", "unknown: mixer-1-state created value:none→running")
}

// fakeGraph has one flour lot.
type fakeGraph struct{ asked int }

func (g *fakeGraph) DQL(_ context.Context, query string, out any) error {
	g.asked++
	if strings.Contains(query, "has(MaterialLot.id)") {
		return json.Unmarshal([]byte(`{"q":[{"uid":"0x1f","id":"flour-lot-0001"}]}`), out)
	}
	return json.Unmarshal([]byte(`{"q":[]}`), out)
}

func TestAlreadyInTheGraph(t *testing.T) {
	s, g := newStore(t), &fakeGraph{}
	for range 2 {
		if err := nameExisting(t.Context(), g, s); err != nil {
			t.Fatal(err)
		}
	}
	if g.asked != len(recordTypes) {
		t.Errorf("asked %d times, want once for each of %d types", g.asked, len(recordTypes))
	}
	send(t, s, event(1, 31, "set", "MaterialLot.id", "string", "flour-lot-0001"),
		event(1, 31, "set", "MaterialLot.quantity", "float", 450.5), note(1, 31, "MaterialLot", "MixerDone"),
		event(2, 31, "set", "MaterialLot.quantity", "float", 400), note(2, 31, "MaterialLot", "MixerDone"))
	want(t, lines(t, s, Query{ID: "flour-lot-0001"}),
		"MixerDone: flour-lot-0001 quantity:?→450.5", "MixerDone: flour-lot-0001 quantity:450.5→400")
}

// The chat's supervisor can choose a lot's ID and unit. Nothing they choose can
// stop records being saved.
func TestAwkwardValues(t *testing.T) {
	s := newStore(t)
	long := strings.Repeat("é", 5000)
	send(t, s, event(1, 1, "set", "MaterialLot.id", "string", long), event(1, 1, "set", "MaterialLot.unitOfMeasure", "string", "k\x00g"+long),
		event(1, 2, "set", "MaterialLot.id", "string", "a\x00b"), event(1, 2, "set", "MaterialLot.changeNote", "string", "not a note"))
	want(t, lines(t, s, Query{ID: "ab"}), "unknown: ab created")
	if got := lines(t, s, Query{ID: cutID(long)}); len(got) != 1 || !strings.HasSuffix(got[0], long) {
		t.Errorf("long ID not found: %.80s", got)
	}
}

// Records are only ever added: PostgreSQL refuses the audit service anything
// else.
func TestCannotChangeRecords(t *testing.T) {
	s := newStore(t)
	job(t, s)
	for _, table := range []string{"changes", "names"} {
		for _, sql := range []string{"UPDATE %s SET uid = 1", "DELETE FROM %s", "TRUNCATE %s", "DROP TABLE %s",
			"ALTER TABLE %s DISABLE TRIGGER ALL"} {
			_, err := s.db.Exec(t.Context(), fmt.Sprintf(sql, table))
			var refused *pgconn.PgError
			if !errors.As(err, &refused) || refused.Code != "42501" {
				t.Errorf("%s: %v, want permission denied", fmt.Sprintf(sql, table), err)
			}
		}
	}
}

func TestHandler(t *testing.T) {
	s := newStore(t)
	job(t, s)
	for path, status := range map[string]int{
		"/history?id=o1": 200, "/history?id=o1&from=2026-12-29T00:00:00%2B10:30&readings=true": 200, "/history?id=nothing": 404,
		"/history": 400, "/history?id=o1&from=yesterday": 400, "/history?id=a%00": 400, "/history?id=" + strings.Repeat("a", maxID+1): 400,
	} {
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if rec.Code != status {
			t.Errorf("%.60s: %d, want %d", path, rec.Code, status)
		}
		if status == http.StatusOK && !json.Valid(rec.Body.Bytes()) {
			t.Errorf("%s: %s", path, rec.Body)
		}
	}
}

func TestParseBadMessages(t *testing.T) {
	for _, m := range []string{"", "{", "{}", `{"type":"other"}`, `{"type":"mutation","event":{}}`, `{"type":"mutation","event":{"uid":-1.5}}`} {
		if _, err := parse([]byte(m), start); err == nil {
			t.Errorf("%q was accepted", m)
		}
	}
}

func TestReadSchema(t *testing.T) {
	if len(recordTypes) != 13 || !slices.Contains(recordTypes, "JobOrder") {
		t.Errorf("types = %q", recordTypes)
	}
	if !slices.Contains(mirrorLinks, "WorkRequest.jobOrders") || slices.Contains(mirrorLinks, "JobOrder.workRequest") {
		t.Errorf("mirrors = %q", mirrorLinks)
	}
}
