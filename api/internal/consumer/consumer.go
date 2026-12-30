package consumer

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/artaro/roomlock/api/events"
	"github.com/artaro/roomlock/api/internal/telemetry"
)

// Consumer names (processed_events.consumer) and their consumer groups.
const (
	NameEmail        = "email"
	NameAnalytics    = "analytics"
	NameExperiments  = "experiments" // spec 015
	GroupEmail       = "roomlock-email"
	GroupAnalytics   = "roomlock-analytics"
	GroupExperiments = "roomlock-experiments"
)

// Back-off and shutdown limits of spec 012 R10 and section 6.5.
const (
	MinBackoff   = time.Second
	MaxBackoff   = 30 * time.Second
	AttemptGrace = 5 * time.Second // an attempt in hand may finish after shutdown
)

// Spec 014 R6: a loop that hasn't moved for StallLimit is stuck. The longest
// healthy gap is one attempt and one back-off, AttemptGrace + MaxBackoff. A poll
// ends after pollLimit, because on an idle topic it would wait forever.
const (
	StallLimit = 60 * time.Second
	pollLimit  = 10 * time.Second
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
	Name   string // NameEmail, NameAnalytics or NameExperiments
	Client *kgo.Client
	Pool   *pgxpool.Pool
	Effect Effect
	Logger *slog.Logger
	// OnEvent is told each event's result and each failed attempt (spec 014
	// R4), as a telemetry.Event value. It may be nil.
	OnEvent func(consumer, result string)
	// Tracing makes each event's span and request ID (spec 014 R8, R9). It may
	// be nil.
	Tracing trace.TracerProvider

	// after waits between retries; tests replace it to record the waits.
	after func(time.Duration) <-chan time.Time
	// Clock is time.Now and pollLimit the constant, unless a test sets them.
	Clock     func() time.Time
	pollLimit time.Duration
	moved     atomic.Pointer[time.Time] // when the loop last moved; keeps the monotonic clock
}

// Healthz answers 200 while each consumer's loop has moved within StallLimit,
// else 503 (spec 014 R6). Call it before the loops start: the time counts from
// here, so a loop that never starts is found too.
func Healthz(consumers ...*Consumer) http.Handler {
	for _, c := range consumers {
		c.beat()
	}
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		for _, c := range consumers {
			if idle := c.now().Sub(*c.moved.Load()); idle > StallLimit {
				c.Logger.Error("consumer loop is stuck", "consumer", c.Name, "idle", idle.String())
				http.Error(w, "stuck: "+c.Name, http.StatusServiceUnavailable)
				return
			}
		}
		_, _ = w.Write([]byte("ok\n"))
	})
}

func (c *Consumer) now() time.Time {
	if c.Clock != nil {
		return c.Clock()
	}
	return time.Now()
}

func (c *Consumer) beat() {
	now := c.now()
	c.moved.Store(&now)
}

func (c *Consumer) count(result string) {
	if c.OnEvent != nil {
		c.OnEvent(c.Name, result)
	}
}

// Run polls and handles records until ctx is done. It does not close the
// client.
func (c *Consumer) Run(ctx context.Context) {
	if c.after == nil {
		c.after = time.After
	}
	if c.pollLimit <= 0 {
		c.pollLimit = pollLimit
	}
	if c.Tracing == nil {
		c.Tracing = noop.NewTracerProvider()
	}
	for ctx.Err() == nil {
		c.pollOnce(ctx)
	}
}

func (c *Consumer) pollOnce(ctx context.Context) {
	pollCtx, cancelPoll := context.WithTimeout(ctx, c.pollLimit)
	fetches := c.Client.PollFetches(pollCtx)
	idle := pollCtx.Err() != nil // pollLimit passed, or ctx is done
	cancelPoll()
	c.beat()
	defer c.Client.AllowRebalance() // on every path, so a fetch error can't stall the group
	fetches.EachError(func(topic string, partition int32, err error) {
		if idle && errors.Is(err, context.DeadlineExceeded) {
			return // not an error: no message came
		}
		if ctx.Err() == nil && !errors.Is(err, context.Canceled) && !errors.Is(err, kgo.ErrClientClosed) {
			c.Logger.Error("consumer fetch failed", "consumer", c.Name, "topic", topic, "partition", partition, "err", err)
		}
	})
	var done []*kgo.Record
	for _, rec := range fetches.Records() {
		if ctx.Err() != nil {
			break // the rest stay uncommitted and are delivered again
		}
		if err := c.process(ctx, rec); err != nil {
			break // stopped before this record was applied: don't commit it
		}
		done = append(done, rec)
		c.beat()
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

// process handles one record in a span of its own, under the request that wrote
// the event. It returns an error only when ctx is done before the event is applied.
func (c *Consumer) process(ctx context.Context, rec *kgo.Record) error {
	var traceparent []string
	for _, h := range rec.Headers {
		if h.Key == "traceparent" {
			traceparent = append(traceparent, string(h.Value))
		}
	}
	ctx, span := telemetry.StartEvent(ctx, c.Tracing, c.Name, traceparent)
	defer span.End()
	ev, err := Decode(rec.Value)
	if err != nil {
		c.Logger.ErrorContext(ctx, "consumer skipped an unreadable message", "consumer", c.Name,
			"topic", rec.Topic, "partition", rec.Partition, "offset", rec.Offset, "reason", err.Error())
		c.count(telemetry.EventSkipped)
		span.SetStatus(codes.Error, "")
		return nil
	}
	return c.retry(ctx, ev)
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
				c.count(telemetry.EventApplied)
				c.Logger.InfoContext(ctx, "consumer applied an event", "consumer", c.Name, "event_id", ev.EventID, "type", ev.Type)
			} else {
				c.count(telemetry.EventDuplicate)
				c.Logger.InfoContext(ctx, "consumer skipped a duplicate event", "consumer", c.Name, "event_id", ev.EventID)
			}
			return nil
		}
		if reason, ok := skipReason(err); ok {
			c.Logger.WarnContext(ctx, "consumer skipped an event", "consumer", c.Name, "event_id", ev.EventID, "reason", reason)
			c.count(telemetry.EventSkipped)
			trace.SpanFromContext(ctx).SetStatus(codes.Error, "")
			return nil
		}
		c.count(telemetry.EventFailed)
		c.beat()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		backoff = nextBackoff(backoff)
		c.Logger.ErrorContext(ctx, "consumer failed to apply an event", "consumer", c.Name, "event_id", ev.EventID,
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
