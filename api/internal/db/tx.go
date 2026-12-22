package db

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// commitTimeout limits every COMMIT through InTx, whether or not the client is
// still there. After it, the write may still have worked.
const commitTimeout = 5 * time.Second

// Beginner starts a transaction; *pgxpool.Pool satisfies it.
type Beginner interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

// InTx is pgx.BeginFunc, but once COMMIT has started it waits for the answer
// even when ctx is cancelled. Everything before COMMIT still stops with ctx.
//
// pgx gives up on a cancelled COMMIT at once, while Postgres may finish it a
// moment later. Use InTx when something after the transaction needs its result
// to be visible, such as spec 013's version change (R4).
func InTx(ctx context.Context, db Beginner, fn func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, detachedCommit{db}, fn)
}

type detachedCommit struct{ Beginner }

func (d detachedCommit) Begin(ctx context.Context) (pgx.Tx, error) {
	tx, err := d.Beginner.Begin(ctx)
	if err != nil {
		return nil, err
	}
	return detachedCommitTx{tx}, nil
}

type detachedCommitTx struct{ pgx.Tx }

func (tx detachedCommitTx) Commit(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), commitTimeout)
	defer cancel()
	return tx.Tx.Commit(ctx)
}
