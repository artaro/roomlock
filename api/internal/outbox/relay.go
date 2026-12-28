// Package outbox publishes the booking events that spec 012 writes to the
// outbox_events table. One relay at a time, chosen with a Postgres advisory
// lock, reads unpublished rows in id order, produces them to Kafka, and marks
// them published only after the broker acknowledged every record.
package outbox

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Defaults from spec 012 R6, R14 and R15.
const (
	LockKey           = "outbox:relay"
	RelayBatchSize    = 100
	RelayPollInterval = 500 * time.Millisecond
	LeaderRetry       = 5 * time.Second
	PublishTimeout    = 5 * time.Second
	MinBackoff        = time.Second
	MaxBackoff        = 30 * time.Second
	CleanupInterval   = time.Hour
	CleanupBatchSize  = 1000
)

// Message is one Kafka record.
type Message struct {
	Key         string // decimal booking ID
	Value       []byte // message_json of spec 012 section 6.3
	Traceparent string // sent as a header of that name unless empty (spec 014 R8)
}

// Publisher sends a batch and returns nil only when the broker acknowledged
// every record.
type Publisher interface {
	EnsureTopic(ctx context.Context) error
	Publish(ctx context.Context, msgs []Message) error
}

// Relay is the outbox relay of spec 012 section 6.4. A zero or negative
// duration or size means its default.
type Relay struct {
	Pool           *pgxpool.Pool
	Publisher      Publisher
	LockKey        string
	BatchSize      int
	PollInterval   time.Duration
	LeaderRetry    time.Duration
	PublishTimeout time.Duration
	Logger         *slog.Logger

	// after waits between passes; tests replace it to record the waits.
	after func(time.Duration) <-chan time.Time
	// cleanupInterval is CleanupInterval unless a test sets it.
	cleanupInterval time.Duration
	// beforeMark runs before the published_at UPDATE; a test makes it fail
	// to show that an unmarked batch is published again (R9).
	beforeMark func(ids []int64) error
}

const (
	batchSQL = `
		SELECT id, booking_id, payload || jsonb_build_object('eventId', event_id, 'type', event_type, 'version', 1),
		       COALESCE(traceparent, '')
		FROM outbox_events
		WHERE published_at IS NULL
		ORDER BY id
		LIMIT $1`
	markSQL     = `UPDATE outbox_events SET published_at = clock_timestamp() WHERE id = ANY($1)`
	attemptsSQL = `UPDATE outbox_events SET publish_attempts = publish_attempts + 1 WHERE id = ANY($1)`
	cleanupSQL  = `
		DELETE FROM outbox_events
		WHERE id IN (SELECT id FROM outbox_events
		             WHERE published_at IS NOT NULL AND published_at < now() - interval '7 days'
		             ORDER BY published_at LIMIT $1)`
	tryLockSQL = `SELECT pg_try_advisory_lock(hashtextextended($1, 0))`
	unlockSQL  = `SELECT pg_advisory_unlock(hashtextextended($1, 0))`
)

func (r *Relay) defaults() {
	if r.LockKey == "" {
		r.LockKey = LockKey
	}
	if r.BatchSize <= 0 {
		r.BatchSize = RelayBatchSize
	}
	if r.PollInterval <= 0 {
		r.PollInterval = RelayPollInterval
	}
	if r.LeaderRetry <= 0 {
		r.LeaderRetry = LeaderRetry
	}
	if r.PublishTimeout <= 0 {
		r.PublishTimeout = PublishTimeout
	}
	if r.Logger == nil {
		r.Logger = slog.Default()
	}
	if r.after == nil {
		r.after = time.After
	}
	if r.cleanupInterval <= 0 {
		r.cleanupInterval = CleanupInterval
	}
}

// Run tries to become leader every LeaderRetry and, while leader, publishes.
// It returns when ctx is done.
func (r *Relay) Run(ctx context.Context) {
	r.defaults()
	for ctx.Err() == nil {
		r.lead(ctx)
		if !r.wait(ctx, r.LeaderRetry) {
			return
		}
	}
}

func (r *Relay) wait(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-r.after(d):
		return true
	}
}

// lead takes the leader lock on one pooled connection and runs the publish
// loop on it until ctx is done or a statement on that connection fails.
// A connection that might still hold the lock never goes back to the pool.
func (r *Relay) lead(ctx context.Context) {
	c, err := r.Pool.Acquire(ctx)
	if err != nil {
		if ctx.Err() == nil {
			r.Logger.Warn("outbox relay: acquire connection", "err", err)
		}
		return
	}
	drop := func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = c.Conn().Close(closeCtx)
		c.Release()
	}
	var leader bool
	if err := c.QueryRow(ctx, tryLockSQL, r.LockKey).Scan(&leader); err != nil {
		if ctx.Err() == nil {
			r.Logger.Warn("outbox relay: try leader lock", "err", err)
		}
		drop()
		return
	}
	if !leader {
		c.Release()
		return
	}
	r.Logger.Info("outbox relay is leader")
	err = r.loop(ctx, c)
	if ctx.Err() != nil {
		unlockCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		var unlocked bool
		uerr := c.QueryRow(unlockCtx, unlockSQL, r.LockKey).Scan(&unlocked)
		cancel()
		if uerr == nil && unlocked {
			c.Release()
		} else {
			drop()
		}
		r.Logger.Info("outbox relay stopped leading")
		return
	}
	r.Logger.Error("outbox relay lost its leader connection", "err", err)
	drop()
}

type row struct {
	id          int64
	key         int64
	value       []byte
	traceparent string // "" for NULL
}

// loop publishes until ctx is done or a statement on c fails, which it
// returns. No transaction is open while it waits for the broker: each
// statement on c is its own implicit transaction.
func (r *Relay) loop(ctx context.Context, c *pgxpool.Conn) error {
	var backoff time.Duration
	var nextCleanup time.Time
	topicReady := false
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if now := time.Now(); !now.Before(nextCleanup) {
			if _, err := r.cleanup(ctx, c); err != nil {
				return err
			}
			nextCleanup = now.Add(r.cleanupInterval)
		}
		rows, err := r.readBatch(ctx, c)
		if err != nil {
			return err
		}
		var pubErr error
		if !topicReady {
			pubErr = r.withTimeout(ctx, r.Publisher.EnsureTopic)
			topicReady = pubErr == nil
		}
		if pubErr == nil && len(rows) > 0 {
			msgs := make([]Message, len(rows))
			for i, rw := range rows {
				msgs[i] = Message{Key: formatID(rw.key), Value: rw.value, Traceparent: rw.traceparent}
			}
			pubErr = r.withTimeout(ctx, func(ctx context.Context) error { return r.Publisher.Publish(ctx, msgs) })
		}
		ids := make([]int64, len(rows))
		for i, rw := range rows {
			ids[i] = rw.id
		}
		if pubErr != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			backoff = nextBackoff(backoff)
			r.Logger.Warn("outbox publish failed", "events", len(rows), "retry_in", backoff.String(), "err", pubErr)
			if len(ids) > 0 {
				if _, err := c.Exec(ctx, attemptsSQL, ids); err != nil {
					return err
				}
			}
			if !r.wait(ctx, backoff) {
				return ctx.Err()
			}
			continue
		}
		backoff = 0
		if len(ids) > 0 {
			if r.beforeMark != nil {
				if err := r.beforeMark(ids); err != nil {
					return err
				}
			}
			if _, err := c.Exec(ctx, markSQL, ids); err != nil {
				return err
			}
			r.Logger.Info("outbox events published", "events", len(ids), "first_id", ids[0], "last_id", ids[len(ids)-1])
		}
		if len(rows) == r.BatchSize {
			continue
		}
		if !r.wait(ctx, r.PollInterval) {
			return ctx.Err()
		}
	}
}

func (r *Relay) withTimeout(ctx context.Context, fn func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(ctx, r.PublishTimeout)
	defer cancel()
	return fn(ctx)
}

func (r *Relay) readBatch(ctx context.Context, c *pgxpool.Conn) ([]row, error) {
	rs, err := c.Query(ctx, batchSQL, r.BatchSize)
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	var out []row
	for rs.Next() {
		var rw row
		if err := rs.Scan(&rw.id, &rw.key, &rw.value, &rw.traceparent); err != nil {
			return nil, err
		}
		out = append(out, rw)
	}
	return out, rs.Err()
}

// cleanup deletes published rows older than 7 days, CleanupBatchSize per
// statement, until a statement deletes fewer (R15). It returns how many
// statements it ran.
func (r *Relay) cleanup(ctx context.Context, c *pgxpool.Conn) (int, error) {
	statements := 0
	var total int64
	for {
		tag, err := c.Exec(ctx, cleanupSQL, CleanupBatchSize)
		if err != nil {
			return statements, err
		}
		statements++
		total += tag.RowsAffected()
		if tag.RowsAffected() < CleanupBatchSize {
			break
		}
	}
	if total > 0 {
		r.Logger.Info("outbox cleanup deleted published events", "events", total)
	}
	return statements, nil
}

func nextBackoff(d time.Duration) time.Duration {
	if d < MinBackoff {
		return MinBackoff
	}
	return min(2*d, MaxBackoff)
}

// ErrNoBrokers is returned by NewKafkaPublisher without seed brokers.
var ErrNoBrokers = errors.New("outbox: no Kafka brokers")
