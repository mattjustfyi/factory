package audit

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
)

const (
	// topic is where Dgraph sends its change events. The name is Dgraph's own.
	topic = "dgraph-cdc"
	// group is how Redpanda remembers how far the audit service has read.
	group = "audit"
	// batchSize is the most events saved at once.
	batchSize = 1000
	// retryEvery is how long to wait after something fails.
	retryEvery = 2 * time.Second
	// namesPage is how many records to ask Dgraph for at once.
	namesPage = 5000
)

// Graph runs a DQL query. *graph.Client is one.
type Graph interface {
	DQL(ctx context.Context, query string, out any) error
}

// Copy copies change events from Redpanda at broker into the store until ctx
// ends. Each is marked as read only once it's saved, so if anything stops, it
// carries on from there.
func Copy(ctx context.Context, broker string, g Graph, s *Store) error {
	client, err := kgo.NewClient(
		kgo.SeedBrokers(broker),
		kgo.ConsumerGroup(group),
		kgo.ConsumeTopics(topic),
		kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()),
		kgo.DisableAutoCommit(),
	)
	if err != nil {
		return fmt.Errorf("audit: kafka client: %w", err)
	}
	defer client.Close()

	// Before the first event, which may be about a record that's already there.
	if !retry(ctx, "name what's already in the graph", func() error { return nameExisting(ctx, g, s) }) {
		return nil
	}
	for {
		fetches := client.PollRecords(ctx, batchSize)
		if ctx.Err() != nil {
			return nil
		}
		fetches.EachError(func(_ string, _ int32, err error) {
			slog.Error("read change events", "err", err)
		})
		var changes []change
		fetches.EachRecord(func(r *kgo.Record) {
			c, err := parse(r.Value, r.Timestamp)
			if err != nil {
				// It would fail every time, and hold up the rest.
				slog.Error("change event left out", "offset", r.Offset, "err", err)
				return
			}
			changes = append(changes, c)
		})
		if fetches.NumRecords() == 0 {
			continue
		}
		if !retry(ctx, "save changes", func() error { return s.add(ctx, changes) }) {
			return nil
		}
		// If this fails, they're read again later, and skipped as already there.
		if err := client.CommitUncommittedOffsets(ctx); err != nil {
			slog.Warn("mark change events as read", "err", err)
		}
	}
}

// retry runs fn until it works. It reports false if ctx ends first.
func retry(ctx context.Context, what string, fn func() error) bool {
	for {
		err := fn()
		if err == nil {
			return true
		}
		if ctx.Err() != nil {
			return false
		}
		slog.Error("couldn't "+what+", trying again", "err", err)
		select {
		case <-ctx.Done():
			return false
		case <-time.After(retryEvery):
		}
	}
}

// nameExisting saves which record each node in the graph is, the first time the
// audit service runs. An event has only the node's uid.
func nameExisting(ctx context.Context, g Graph, s *Store) error {
	if needed, err := s.needsNames(ctx); err != nil || !needed {
		return err
	}
	var records []record
	for _, t := range recordTypes {
		after := "0x0"
		for {
			var data struct {
				Q []struct {
					UID string `json:"uid"`
					ID  string `json:"id"`
				} `json:"q"`
			}
			query := fmt.Sprintf("{ q(func: has(%s.id), first: %d, after: %s) { uid id: %s.id } }", t, namesPage, after, t)
			if err := g.DQL(ctx, query, &data); err != nil {
				return fmt.Errorf("audit: name every %s: %w", t, err)
			}
			for _, n := range data.Q {
				uid, err := strconv.ParseInt(n.UID, 0, 64)
				if err != nil {
					return fmt.Errorf("audit: name every %s: %w", t, err)
				}
				records = append(records, record{uid, t, n.ID})
				after = n.UID
			}
			if len(data.Q) < namesPage {
				break
			}
		}
	}
	slog.Info("named what's already in the graph", "records", len(records))
	return s.addExisting(ctx, records)
}
