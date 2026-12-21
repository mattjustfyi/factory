package sim

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/mattjustfyi/factory/internal/messages"
)

// KafkaPublisher publishes updates to the machine-updates topic on Redpanda.
// It waits for every in-sync replica to confirm each message and writes
// idempotently, so an update logged as sent really is on the topic, once.
type KafkaPublisher struct {
	client *kgo.Client
}

// NewKafkaPublisher connects lazily to the given brokers (comma-separated).
func NewKafkaPublisher(brokers string) (*KafkaPublisher, error) {
	seeds := strings.Split(brokers, ",")
	for i := range seeds {
		seeds[i] = strings.TrimSpace(seeds[i])
	}
	client, err := kgo.NewClient(
		kgo.SeedBrokers(seeds...),
		kgo.DefaultProduceTopic(messages.Topic),
		kgo.RequiredAcks(kgo.AllISRAcks()),
		kgo.RecordDeliveryTimeout(publishTimeout),
	)
	if err != nil {
		return nil, fmt.Errorf("sim: kafka client: %w", err)
	}
	return &KafkaPublisher{client}, nil
}

// Publish sends u, keyed by its equipment ID, and waits for confirmation.
func (p *KafkaPublisher) Publish(ctx context.Context, u messages.Update) error {
	value, err := json.Marshal(u)
	if err != nil {
		return err
	}
	rec := &kgo.Record{Key: u.Key(), Value: value}
	return p.client.ProduceSync(ctx, rec).FirstErr()
}

// Close flushes anything buffered and disconnects.
func (p *KafkaPublisher) Close() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	p.client.Flush(ctx)
	p.client.Close()
}
