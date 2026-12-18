package consumer

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/artaro/roomlock/api/events"
)

// Consumer names (processed_events.consumer) and their consumer groups.
const (
	NameEmail      = "email"
	NameAnalytics  = "analytics"
	GroupEmail     = "roomlock-email"
	GroupAnalytics = "roomlock-analytics"
)

// Back-off and shutdown limits of spec 012 R10 and section 6.5.
const (
	MinBackoff   = time.Second
	MaxBackoff   = 30 * time.Second
	AttemptGrace = 5 * time.Second // an attempt in hand may finish after shutdown
)

// Effect applies one new event inside the consumer's transaction.
type Effect func(ctx context.Context, tx pgx.Tx, ev Event) error

// NewClient builds a consumer-group client with section 6.5's settings.
// Extra options come last, so tests can shorten group timeouts.
func NewClient(brokers []string, topic, group string, extra ...kgo.Opt) (*kgo.Client, error) {
	opts := append([]kgo.Opt{
		kgo.SeedBrokers(brokers...),
		kgo.ConsumerGroup(group),
		kgo.ConsumeTopics(topic),
		kgo.DisableAutoCommit(),
		kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()),
		kgo.BlockRebalanceOnPoll(),
	}, extra...)
	return kgo.NewClient(opts...)
}

// Consumer runs one consumer group's loop.
type Consumer struct {
	Name   string // NameEmail or NameAnalytics
	Client *kgo.Client
	Pool   *pgxpool.Pool
	Effect Effect
	Logger *slog.Logger

	// after waits between retries; tests replace it to record the waits.
	after func(time.Duration) <-chan time.Time
}

// Run polls and handles records until ctx is done. It does not close the
// client.
func (c *Consumer) Run(ctx context.Context) {
	if c.after == nil {
		c.after = time.After
	}
	for ctx.Err() == nil {
		c.pollOnce(ctx)
	}
}

func (c *Consumer) pollOnce(ctx context.Context) {
	fetches := c.Client.PollFetches(ctx)
	defer c.Client.AllowRebalance() // on every path, so a fetch error can't stall the group
	fetches.EachError(func(topic string, partition int32, err error) {
		if ctx.Err() == nil && !errors.Is(err, context.Canceled) && !errors.Is(err, kgo.ErrClientClosed) {
			c.Logger.Error("consumer fetch failed", "consumer", c.Name, "topic", topic, "partition", partition, "err", err)
		}
	})
	var done []*kgo.Record
	for _, rec := range fetches.Records() {
		if ctx.Err() != nil {
			break // the rest stay uncommitted and are delivered again
		}
		ev, err := Decode(rec.Value)
		if err != nil {
			c.Logger.Error("consumer skipped an unreadable message", "consumer", c.Name,
				"topic", rec.Topic, "partition", rec.Partition, "offset", rec.Offset, "reason", err.Error())
		} else if err := c.retry(ctx, ev); err != nil {
			break // stopped before this record was applied: don't commit it
		}
		done = append(done, rec)
	}
	if len(done) == 0 {
		return
	}
	commitCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), AttemptGrace)
	defer cancel()
	if err := c.Client.CommitRecords(commitCtx, done...); err != nil {
		c.Logger.Error("consumer offset commit failed", "consumer", c.Name, "records", len(done), "err", err)
	}
}

// retry handles ev until it succeeds, is skipped (R13), or ctx is done. Each
// attempt may outlive ctx's cancellation by AttemptGrace, so the attempt in
// hand at shutdown can finish.
func (c *Consumer) retry(ctx context.Context, ev Event) error {
	var backoff time.Duration
	for {
		actx, cancel := context.WithTimeout(context.WithoutCancel(ctx), AttemptGrace)
		applied, err := c.handle(actx, ev)
		cancel()
		if err == nil {
			if applied {
				c.Logger.Info("consumer applied an event", "consumer", c.Name, "event_id", ev.EventID, "type", ev.Type)
			} else {
				c.Logger.Info("consumer skipped a duplicate event", "consumer", c.Name, "event_id", ev.EventID)
			}
			return nil
		}
		if reason, ok := skipReason(err); ok {
			c.Logger.Warn("consumer skipped an event", "consumer", c.Name, "event_id", ev.EventID, "reason", reason)
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		backoff = nextBackoff(backoff)
		c.Logger.Error("consumer failed to apply an event", "consumer", c.Name, "event_id", ev.EventID,
			"retry_in", backoff.String(), "err", err)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-c.after(backoff):
		}
	}
}

// handle applies ev once: processed_events first, then the effect, in one
// transaction. It reports false for an event this consumer already applied.
func (c *Consumer) handle(ctx context.Context, ev Event) (bool, error) {
	applied := false
	err := pgx.BeginFunc(ctx, c.Pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `INSERT INTO processed_events (consumer, event_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`,
			c.Name, ev.EventID)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		applied = true
		return c.Effect(ctx, tx, ev)
	})
	return applied, err
}

// skipReason reports R13's two skip cases: a foreign-key violation (the
// booking or hotel no longer exists) and a missing user.
func skipReason(err error) (string, bool) {
	if errors.Is(err, errUserNotFound) {
		return "user not found", true
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23503" {
		return pgErr.ConstraintName, true
	}
	return "", false
}

func nextBackoff(d time.Duration) time.Duration {
	if d < MinBackoff {
		return MinBackoff
	}
	return min(2*d, MaxBackoff)
}

// AnalyticsEffect upserts booking_daily_stats for the event's UTC day and
// hotel (section 6.6). Addition commutes, so arrival order doesn't matter.
func AnalyticsEffect(ctx context.Context, tx pgx.Tx, ev Event) error {
	confirmed, revenue, cancelled, refunds := 1, ev.TotalPrice, 0, "0"
	if ev.Type == events.TypeCancelled {
		confirmed, revenue, cancelled = 0, "0", 1
		if ev.RefundAmount != nil {
			refunds = *ev.RefundAmount
		}
	}
	_, err := tx.Exec(ctx, `
		INSERT INTO booking_daily_stats AS s (day, hotel_id, confirmed, confirmed_revenue, cancelled, refunds_owed)
		VALUES (($1::timestamptz AT TIME ZONE 'UTC')::date, $2, $3, $4::numeric, $5, $6::numeric)
		ON CONFLICT (day, hotel_id) DO UPDATE SET
			confirmed         = s.confirmed + EXCLUDED.confirmed,
			confirmed_revenue = s.confirmed_revenue + EXCLUDED.confirmed_revenue,
			cancelled         = s.cancelled + EXCLUDED.cancelled,
			refunds_owed      = s.refunds_owed + EXCLUDED.refunds_owed`,
		ev.OccurredAt, ev.HotelID, confirmed, revenue, cancelled, refunds)
	return err
}

// Cleanup of processed_events (R15): twice the topic's retention.
const (
	CleanupInterval  = time.Hour
	CleanupBatchSize = 1000
)

// CleanupProcessed deletes processed_events rows older than 14 days,
// CleanupBatchSize per statement, until a statement deletes fewer. It
// returns how many statements ran.
func CleanupProcessed(ctx context.Context, pool *pgxpool.Pool) (int, int64, error) {
	statements := 0
	var total int64
	for {
		tag, err := pool.Exec(ctx, `
			DELETE FROM processed_events
			WHERE (consumer, event_id) IN (
				SELECT consumer, event_id FROM processed_events
				WHERE processed_at < now() - interval '14 days'
				ORDER BY processed_at, consumer, event_id LIMIT $1)`, CleanupBatchSize)
		if err != nil {
			return statements, total, err
		}
		statements++
		total += tag.RowsAffected()
		if tag.RowsAffected() < CleanupBatchSize {
			return statements, total, nil
		}
	}
}

// RunCleanup runs CleanupProcessed at once and then every interval until ctx
// is done.
func RunCleanup(ctx context.Context, pool *pgxpool.Pool, interval time.Duration, logger *slog.Logger) {
	if interval <= 0 {
		interval = CleanupInterval
	}
	for {
		if _, n, err := CleanupProcessed(ctx, pool); err != nil {
			if ctx.Err() == nil {
				logger.Error("processed_events cleanup failed", "err", err)
			}
		} else if n > 0 {
			logger.Info("processed_events cleanup deleted rows", "rows", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
		}
	}
}
