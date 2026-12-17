// Command api runs the Roomlock HTTP API.
package main

import (
	"context"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/artaro/roomlock/api/internal/auth"
	"github.com/artaro/roomlock/api/internal/booking"
	"github.com/artaro/roomlock/api/internal/config"
	"github.com/artaro/roomlock/api/internal/db"
	"github.com/artaro/roomlock/api/internal/hold"
	"github.com/artaro/roomlock/api/internal/hotel"
	"github.com/artaro/roomlock/api/internal/httpapi"
	"github.com/artaro/roomlock/api/internal/payment"
	"github.com/artaro/roomlock/api/internal/server"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(logger); err != nil {
		logger.Error("api stopped", "err", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Wait up to 20 s for the database: less than the liveness probe's 30 s,
	// so a slow Postgres after a reboot doesn't get this pod killed.
	connectCtx, cancelConnect := context.WithTimeout(ctx, 20*time.Second)
	pool, err := db.Connect(connectCtx, cfg.DatabaseURL)
	cancelConnect()
	if err != nil {
		return err
	}
	defer pool.Close()

	hasher, err := auth.NewHasher()
	if err != nil {
		return err
	}
	accounts := auth.NewRepository(pool)
	holds := hold.NewRepository(pool)
	bookings := booking.NewService(pool, payment.NewFake(pool), booking.PaymentTimeout)

	// Spec 008 R13: hourly expired-session cleanup, spec 009 R10: hold
	// expiry every 15 seconds, and spec 010 R8: the booking reconciler every
	// 15 seconds. Defers run last-in
	// first-out: cancel, then wait, then the pool above closes, so the loop
	// never runs on a closed pool, even when Serve fails before any signal.
	cleanupCtx, cancelCleanup := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer wg.Wait()
	defer cancelCleanup()
	wg.Add(1)
	go func() {
		defer wg.Done()
		auth.RunSessionCleanup(cleanupCtx, accounts, auth.CleanupInterval, time.Now, logger)
	}()
	wg.Add(1)
	go func() {
		defer wg.Done()
		hold.RunExpiry(cleanupCtx, holds, hold.ExpiryInterval, hold.ExpiryBatchSize, time.Now, logger)
	}()
	wg.Add(1)
	go func() {
		defer wg.Done()
		booking.RunReconciler(cleanupCtx, bookings, booking.ReconcileInterval, booking.ReconcileBatchSize, time.Now, logger)
	}()

	ln, err := net.Listen("tcp", ":"+cfg.Port)
	if err != nil {
		return err
	}
	handler := httpapi.NewRouter(httpapi.Deps{
		Logger: logger,
		DB:     pool,
		Hotels: hotel.NewRepository(pool),

		Auth:         auth.Service{Repository: accounts, Hasher: hasher},
		CookieSecure: cfg.CookieSecure,

		Holds:    holds,
		Bookings: bookings,
	})
	return server.Serve(ctx, ln, handler, cfg.ShutdownTimeout, logger)
}
