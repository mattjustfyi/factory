package audit

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Store is the audit trail's database.
type Store struct {
	db *pgxpool.Pool
}

// Open returns the Store at url. It connects when it's first used, so
// PostgreSQL doesn't have to be up yet.
func Open(ctx context.Context, url string) (*Store, error) {
	db, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, fmt.Errorf("audit: %w", err)
	}
	return &Store{db}, nil
}

// Close closes the Store's connections.
func (s *Store) Close() { s.db.Close() }

const (
	addChange = `INSERT INTO changes (commit_ts, uid, field, operation, value, value_type, sent_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7) ON CONFLICT DO NOTHING`
	addName = `INSERT INTO names (uid, type, id, existed) VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING`
)

// add saves changes, all or none, skipping any that are already there.
func (s *Store) add(ctx context.Context, changes []change) error {
	batch := &pgx.Batch{}
	for _, c := range changes {
		batch.Queue(addChange, c.commit, c.uid, c.field, c.operation, c.value, c.valueType, c.sentAt)
		if recordType, id, ok := c.name(); ok {
			batch.Queue(addName, c.uid, recordType, id, false)
		}
	}
	return s.send(ctx, batch)
}

func (s *Store) send(ctx context.Context, batch *pgx.Batch) error {
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		return tx.SendBatch(ctx, batch).Close()
	})
	if err != nil {
		return fmt.Errorf("audit: save: %w", err)
	}
	return nil
}

// newestLots is the IDs of the last few stock lots added, newest first, even if
// they've since been used up or deleted. Lots that a batch made are left out, as
// they're in their order's history.
func (s *Store) newestLots(ctx context.Context) ([]string, error) {
	rows, _ := s.db.Query(ctx, `SELECT id FROM names
		WHERE type = 'MaterialLot' AND id !~ '-batch-[0-9]+-'
		GROUP BY id ORDER BY max(n) DESC LIMIT 5`)
	ids, err := pgx.AppendRows([]string{}, rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("audit: newest lots: %w", err)
	}
	return ids, nil
}

// record is a node that was already in the graph.
type record struct {
	uid              int64
	recordType, name string
}

// needsNames reports whether the audit trail is new, with no names yet.
func (s *Store) needsNames(ctx context.Context) (bool, error) {
	var none bool
	if err := s.db.QueryRow(ctx, `SELECT NOT EXISTS (SELECT FROM names)`).Scan(&none); err != nil {
		return false, fmt.Errorf("audit: %w", err)
	}
	return none, nil
}

// addExisting saves the names of what was in the graph before the audit trail
// started. Everything newer is named by its own change events.
func (s *Store) addExisting(ctx context.Context, records []record) error {
	batch := &pgx.Batch{}
	for _, r := range records {
		batch.Queue(addName, r.uid, r.recordType, cutID(r.name), true)
	}
	return s.send(ctx, batch)
}
