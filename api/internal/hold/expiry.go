package hold

import (
	"context"
	"log/slog"
	"time"
)

// Expirer is what RunExpiry needs; *Repository satisfies it.
type Expirer interface {
	ExpireHolds(ctx context.Context, now time.Time, batchSize int) (int, error)
}

// RunExpiry drains expired holds once at start, then every interval, until
// ctx is cancelled (R10). Each drain repeats ExpireHolds while it returns a
// full batch. interval <= 0 means ExpiryInterval and batchSize <= 0 means
// ExpiryBatchSize, so the ticker never panics and the drain never spins.
func RunExpiry(ctx context.Context, expirer Expirer, interval time.Duration, batchSize int, now func() time.Time, logger *slog.Logger) {
	if interval <= 0 {
		interval = ExpiryInterval
	}
	if batchSize <= 0 {
		batchSize = ExpiryBatchSize
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		drain(ctx, expirer, batchSize, now, logger)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func drain(ctx context.Context, expirer Expirer, batchSize int, now func() time.Time, logger *slog.Logger) {
	for ctx.Err() == nil {
		n, err := expirer.ExpireHolds(ctx, now().UTC(), batchSize)
		if err != nil {
			if ctx.Err() == nil {
				logger.Error("expire holds", "err", err)
			}
			return
		}
		if n > 0 {
			logger.Info("expired holds", "count", n)
		}
		if n < batchSize {
			return
		}
	}
}
