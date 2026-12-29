package audit

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mattjustfyi/factory/internal/graph"
)

// maxChanges is the most changed fields in one answer. An order has about 500.
const maxChanges = 5000

// Query is what to look up.
type Query struct {
	ID string // an order, batch, lot, machine or anything else in the graph
	// From and To limit it to changes that arrived then. Zero is no limit.
	From, To time.Time
	Readings bool // include what machines reported
}

// History is what happened to one record, oldest first.
type History struct {
	ID   string `json:"id"`
	Type string `json:"type"`
	// Cut is true if there were too many changes, so the oldest are left out.
	Cut     bool     `json:"cut,omitempty"`
	Commits []Commit `json:"commits"`
}

// Commit is changes that were saved together.
type Commit struct {
	Number int64 `json:"number"`
	// At is the note's time, or when the change reached Redpanda.
	At time.Time `json:"at"`
	// Note is who and why. It's nil if the change had none that can be read.
	Note *graph.Note `json:"note,omitempty"`
	// Dropped is set if this was the whole graph, or part of it, being cleared.
	Dropped string   `json:"dropped,omitempty"`
	Records []Record `json:"records,omitempty"`
}

// Record is what one commit changed on one record.
type Record struct {
	Type    string  `json:"type"`
	ID      string  `json:"id"`
	Created bool    `json:"created,omitempty"`
	Deleted bool    `json:"deleted,omitempty"`
	Fields  []Field `json:"fields"`
}

// Field is one field's change. A value is nil if the field had or has none.
type Field struct {
	Name string  `json:"name"`
	Old  *string `json:"old"`
	New  *string `json:"new"`
	// OldUnknown is true if the field was last set before the audit trail
	// started.
	OldUnknown bool `json:"oldUnknown,omitempty"`
}

// The changes to a record and to those whose IDs start with its own, such as an
// order's batches. A machine's also has the jobs it was given. Each comes with
// the same field's change before it. '.' is the character after '-'.
const historyQuery = `
WITH mine AS (
	SELECT uid, bool_or(id = $1) AS exact, bool_or(existed) AS existed FROM names
	WHERE id = $1 OR (id > $1 || '-' AND id < $1 || '.') GROUP BY uid
), picked AS (
	SELECT c.* FROM changes c JOIN mine USING (uid)
	UNION
	SELECT c.* FROM changes c
	WHERE c.field = 'JobOrder.equipment' AND c.value IN (SELECT uid::text FROM mine WHERE exact)
	UNION
	SELECT c.* FROM changes c
	WHERE c.uid = 0 AND c.seq > (SELECT min(f.seq) FROM changes f JOIN mine USING (uid))
)
SELECT c.seq, c.commit_ts, c.uid, c.field, c.operation, c.value, c.value_type, c.sent_at,
	b.value, b.operation, coalesce(m.existed, false)
FROM picked c
LEFT JOIN mine m USING (uid)
LEFT JOIN LATERAL (
	SELECT value, operation FROM changes
	WHERE uid = c.uid AND field = c.field AND seq < c.seq ORDER BY seq DESC LIMIT 1
) b ON c.uid <> 0
WHERE c.field <> ALL ($2) AND c.field NOT LIKE '%.changeNote'
	AND ($3 OR c.field NOT LIKE 'EquipmentProperty.%')
	AND ($4::timestamptz IS NULL OR c.sent_at >= $4) AND ($5::timestamptz IS NULL OR c.sent_at <= $5)
	-- A write that changed nothing is left out.
	AND CASE WHEN c.operation = 'set' THEN b.value IS NULL OR b.operation = 'del' OR b.value <> c.value
		ELSE b.value IS NULL OR b.operation <> 'del' END
ORDER BY c.seq DESC LIMIT $6`

type row struct {
	seq, commit, uid                   int64
	field, operation, value, valueType string
	sentAt                             time.Time
	before, beforeOperation            *string
	existed                            bool
}

// link is the uid a value points at, or 0 if it isn't a link.
func (r row) link(value string) int64 {
	if r.valueType != "uid" {
		return 0
	}
	uid, _ := strconv.ParseInt(value, 10, 64)
	return uid
}

// History returns what happened to a record, or nil if there's no record of it.
func (s *Store) History(ctx context.Context, q Query) (*History, error) {
	h := &History{ID: q.ID, Commits: []Commit{}}
	err := pgx.BeginTxFunc(ctx, s.db, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `SELECT type FROM names WHERE id = $1 ORDER BY n DESC LIMIT 1`, q.ID).Scan(&h.Type)
		if err != nil {
			return err
		}
		found, err := tx.Query(ctx, historyQuery, q.ID, mirrorLinks, q.Readings, orNull(q.From), orNull(q.To), maxChanges+1)
		if err != nil {
			return err
		}
		rows, err := pgx.CollectRows(found, func(r pgx.CollectableRow) (c row, err error) {
			err = r.Scan(&c.seq, &c.commit, &c.uid, &c.field, &c.operation, &c.value, &c.valueType, &c.sentAt,
				&c.before, &c.beforeOperation, &c.existed)
			return c, err
		})
		if err != nil {
			return err
		}
		if len(rows) > maxChanges {
			rows, h.Cut = rows[:maxChanges], true
		}
		slices.Reverse(rows)
		notes, err := readNotes(ctx, tx, rows)
		if err != nil {
			return err
		}
		names, err := readNames(ctx, tx, rows)
		if err != nil {
			return err
		}
		h.Commits = commits(q.ID, rows, notes, names)
		return nil
	})
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("audit: history of %s: %w", q.ID, err)
	}
	return h, nil
}

func orNull(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

// readNotes returns the note of each commit that has one.
func readNotes(ctx context.Context, tx pgx.Tx, rows []row) (map[int64]*graph.Note, error) {
	var numbers []int64
	for _, r := range rows {
		numbers = append(numbers, r.commit)
	}
	found, err := tx.Query(ctx, `SELECT DISTINCT ON (commit_ts) commit_ts, value FROM changes
		WHERE commit_ts = ANY ($1) AND field LIKE '%.changeNote' AND operation = 'set' ORDER BY commit_ts, seq`, slices.Compact(numbers))
	if err != nil {
		return nil, err
	}
	notes := map[int64]*graph.Note{}
	var number int64
	var value string
	_, err = pgx.ForEachRow(found, []any{&number, &value}, func() error {
		var note graph.Note
		// Someone signed in to Dgraph could write anything here.
		if json.Unmarshal([]byte(text(value)), &note) == nil {
			notes[number] = &note
		}
		return nil
	})
	return notes, err
}

type name struct{ recordType, id string }

// readNames returns the record that each node in rows is, as last named.
func readNames(ctx context.Context, tx pgx.Tx, rows []row) (map[int64]name, error) {
	uids := map[int64]bool{}
	for _, r := range rows {
		uids[r.uid] = true
		uids[r.link(r.value)] = true
		if r.before != nil {
			uids[r.link(*r.before)] = true
		}
	}
	var wanted []int64
	for uid := range uids {
		wanted = append(wanted, uid)
	}
	found, err := tx.Query(ctx, `SELECT DISTINCT ON (uid) uid, type, id FROM names WHERE uid = ANY ($1) ORDER BY uid, n DESC`, wanted)
	if err != nil {
		return nil, err
	}
	names := map[int64]name{}
	var uid int64
	var n name
	_, err = pgx.ForEachRow(found, []any{&uid, &n.recordType, &n.id}, func() error {
		names[uid] = n
		return nil
	})
	return names, err
}

// commits groups rows, which are in order, by commit and then by record. The
// record that was asked for goes first.
func commits(id string, rows []row, notes map[int64]*graph.Note, names map[int64]name) []Commit {
	out := []Commit{}
	for len(rows) > 0 {
		first := rows[0]
		n := 1
		for n < len(rows) && rows[n].commit == first.commit {
			n++
		}
		c := Commit{Number: first.commit, At: first.sentAt, Note: notes[first.commit]}
		if c.Note != nil {
			if at, err := time.Parse(time.RFC3339, c.Note.At); err == nil {
				c.At = at
			}
		}
		records := map[int64]*Record{}
		for _, r := range rows[:n] {
			if r.uid == 0 {
				c.Dropped = strings.TrimSpace(strings.TrimPrefix(r.operation, "drop-") + " " + r.field)
				continue
			}
			rec := records[r.uid]
			if rec == nil {
				rec = &Record{Type: names[r.uid].recordType, ID: names[r.uid].id, Fields: []Field{}}
				if rec.ID == "" { // named in a commit that was missed
					rec.Type, _, _ = strings.Cut(r.field, ".")
					rec.ID = shown(r.uid)
				}
				records[r.uid] = rec
			}
			rec.add(r, names)
		}
		for _, rec := range records {
			slices.SortFunc(rec.Fields, func(a, b Field) int { return cmp.Compare(a.Name, b.Name) })
			// An ID that was only written again has nothing to show.
			if rec.Created || rec.Deleted || len(rec.Fields) > 0 {
				c.Records = append(c.Records, *rec)
			}
		}
		slices.SortFunc(c.Records, func(a, b Record) int {
			if a.ID == id != (b.ID == id) {
				if a.ID == id {
					return -1
				}
				return 1
			}
			return cmp.Or(cmp.Compare(a.ID, b.ID), cmp.Compare(a.Type, b.Type))
		})
		if c.Dropped != "" || len(c.Records) > 0 {
			out = append(out, c)
		}
		rows = rows[n:]
	}
	return out
}

func (rec *Record) add(r row, names map[int64]name) {
	_, field, _ := strings.Cut(r.field, ".")
	if field == "id" {
		rec.Created = rec.Created || r.operation == "set" && !(r.existed && r.before == nil)
		rec.Deleted = rec.Deleted || r.operation == "del"
		return
	}
	show := func(value string) *string {
		s := text(value)
		if uid := r.link(value); uid != 0 {
			s = shown(uid)
			if n, ok := names[uid]; ok {
				s = n.id
			}
		}
		return &s
	}
	f := Field{Name: field}
	switch {
	case r.before != nil && *r.beforeOperation == "set":
		f.Old = show(*r.before)
	case r.before == nil:
		f.OldUnknown = r.existed
	}
	if r.operation == "set" {
		f.New = show(r.value)
	}
	rec.Fields = append(rec.Fields, f)
}

// shown is a node with no known name.
func shown(uid int64) string { return fmt.Sprintf("node %#x", uid) }

// text is a JSON value as the page shows it.
func text(value string) string {
	var s string
	if json.Unmarshal([]byte(value), &s) == nil {
		return s
	}
	return value
}
