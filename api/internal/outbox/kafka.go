package outbox

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"

	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"
)

// Topic settings of spec 012 R14.
const (
	TopicPartitions        = 3
	TopicReplicationFactor = 1
	TopicRetentionMs       = "604800000" // 7 days
)

// KafkaPublisher produces outbox messages with franz-go.
type KafkaPublisher struct {
	client *kgo.Client
	admin  *kadm.Client
	topic  string
	logger *slog.Logger
}

// NewKafkaPublisher connects lazily to brokers; nothing is dialled until the
// first request.
func NewKafkaPublisher(brokers []string, topic string, logger *slog.Logger) (*KafkaPublisher, error) {
	if len(brokers) == 0 {
		return nil, ErrNoBrokers
	}
	client, err := kgo.NewClient(
		kgo.SeedBrokers(brokers...),
		kgo.DefaultProduceTopic(topic),
		// Acks from all in-sync replicas, with idempotent writes: both are
		// franz-go's defaults (idempotency has no option to turn it on, only
		// DisableIdempotentWrite, which is not used). Set here so a reader
		// sees them.
		kgo.RequiredAcks(kgo.AllISRAcks()),
		// Without this, a record that may already have been sent ignores the
		// batch's 5-second timeout and a shutdown, so Publish blocks for as
		// long as the broker is gone. A retry can then store a record twice,
		// which consumers already expect (R9).
		kgo.AllowIdempotentProduceCancellation(),
	)
	if err != nil {
		return nil, err
	}
	return &KafkaPublisher{client: client, admin: kadm.NewClient(client), topic: topic, logger: logger}, nil
}

// Close closes the Kafka client.
func (p *KafkaPublisher) Close() { p.client.Close() }

// EnsureTopic creates the topic with R14's settings when it is missing, and
// uses an existing one as it is, warning when it doesn't have 3 partitions.
func (p *KafkaPublisher) EnsureTopic(ctx context.Context) error {
	topics, err := p.admin.ListTopics(ctx, p.topic)
	if err != nil {
		return fmt.Errorf("list topic %s: %w", p.topic, err)
	}
	d, ok := topics[p.topic]
	if ok && d.Err == nil {
		if n := len(d.Partitions); n != TopicPartitions {
			p.logger.Warn("outbox topic has an unexpected partition count", "topic", p.topic, "partitions", n, "want", TopicPartitions)
		}
		return nil
	}
	if ok && !errors.Is(d.Err, kerr.UnknownTopicOrPartition) {
		return fmt.Errorf("describe topic %s: %w", p.topic, d.Err)
	}
	retention, cleanup := TopicRetentionMs, "delete"
	resp, err := p.admin.CreateTopic(ctx, TopicPartitions, TopicReplicationFactor,
		map[string]*string{"retention.ms": &retention, "cleanup.policy": &cleanup}, p.topic)
	if err == nil {
		err = resp.Err
	}
	if err != nil && !errors.Is(err, kerr.TopicAlreadyExists) {
		return fmt.Errorf("create topic %s: %w", p.topic, err)
	}
	p.logger.Info("outbox topic created", "topic", p.topic, "partitions", TopicPartitions)
	return nil
}

// Publish produces msgs in order and returns nil only when the broker
// acknowledged all of them.
func (p *KafkaPublisher) Publish(ctx context.Context, msgs []Message) error {
	records := make([]*kgo.Record, len(msgs))
	for i, m := range msgs {
		records[i] = &kgo.Record{Key: []byte(m.Key), Value: m.Value}
		if m.Traceparent != "" {
			records[i].Headers = []kgo.RecordHeader{{Key: "traceparent", Value: []byte(m.Traceparent)}}
		}
	}
	return p.client.ProduceSync(ctx, records...).FirstErr()
}

func formatID(id int64) string { return strconv.FormatInt(id, 10) }
