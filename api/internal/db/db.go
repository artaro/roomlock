// Package db opens the Postgres connection pool.
package db

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Connect creates a pgx pool and waits until the database answers a ping,
// retrying every second until ctx ends, so an API that starts before its
// database (after a server reboot) waits instead of crash-looping into
// Kubernetes' growing restart back-off. When ctx ends first, it returns the
// last ping error: startup still fails on a database that never comes up.
func Connect(ctx context.Context, url string) (*pgxpool.Pool, error) {
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, fmt.Errorf("create pool: %w", err)
	}
	for {
		err := pool.Ping(ctx)
		if err == nil {
			return pool, nil
		}
		select {
		case <-ctx.Done():
			pool.Close()
			return nil, fmt.Errorf("ping database: %w", err)
		case <-time.After(time.Second):
		}
	}
}
