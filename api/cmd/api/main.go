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

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/otel/trace"

	"github.com/artaro/roomlock/api/events"
	"github.com/artaro/roomlock/api/internal/auth"
	"github.com/artaro/roomlock/api/internal/booking"
	"github.com/artaro/roomlock/api/internal/config"
	"github.com/artaro/roomlock/api/internal/db"
	"github.com/artaro/roomlock/api/internal/experiment"
	"github.com/artaro/roomlock/api/internal/hold"
	"github.com/artaro/roomlock/api/internal/hotel"
	"github.com/artaro/roomlock/api/internal/httpapi"
	"github.com/artaro/roomlock/api/internal/outbox"
	"github.com/artaro/roomlock/api/internal/payment"
	"github.com/artaro/roomlock/api/internal/searchcache"
	"github.com/artaro/roomlock/api/internal/server"
	"github.com/artaro/roomlock/api/internal/telemetry"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, logger); err != nil {
		logger.Error("api stopped", "err", err)
		os.Exit(1)
	}
}

// run serves the API until ctx is done.
func run(ctx context.Context, logger *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	// Spec 014. Deferred first, so the last spans are sent after everything
	// below has stopped (R13).
	logger = slog.New(telemetry.LogHandler(logger.Handler()))
	tracing, flushTraces, err := telemetry.StartTracing("api", cfg.TraceEndpoint, logger)
	if err != nil {
		return err
	}
	defer flushTraces(ctx)

	// Wait up to 20 s for the database: less than the liveness probe's 30 s,
	// so a slow Postgres after a reboot doesn't get this pod killed.
	connectCtx, cancelConnect := context.WithTimeout(ctx, 20*time.Second)
	pool, err := db.Connect(connectCtx, cfg.DatabaseURL, telemetry.PostgresTracer(tracing))
	cancelConnect()
	if err != nil {
		return err
	}
	defer pool.Close()

	reg := prometheus.NewRegistry() // spec 014
	telemetry.RegisterPool(reg, pool)
	telemetry.RegisterOutbox(reg, pool, logger)
	taskSucceeded := telemetry.TaskSuccess(reg)

	hasher, err := auth.NewHasher()
	if err != nil {
		return err
	}
	accounts := auth.NewRepository(pool)
	hotels, searchChanged, closeHotels, err := newHotels(pool, cfg.RedisAddr, telemetry.CacheLookups(reg), tracing, logger)
	if err != nil {
		return err
	}
	defer closeHotels() // after the wait below: the last expiry still reports to it
	holds := hold.NewRepository(pool)
	holds.SearchChanged = searchChanged
	bookings := booking.NewService(pool, payment.NewFake(pool), booking.PaymentTimeout)
	bookings.SearchChanged = searchChanged

	// Spec 008 R13: hourly expired-session cleanup, spec 009 R10: hold
	// expiry every 15 seconds, and spec 010 R8: the booking reconciler every
	// 15 seconds, and spec 012 R6: the outbox relay. Defers run last-in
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
		hold.RunExpiry(cleanupCtx, holds, hold.ExpiryInterval, hold.ExpiryBatchSize, time.Now, logger,
			func() { taskSucceeded(telemetry.TaskHoldExpiry) })
	}()
	wg.Add(1)
	go func() {
		defer wg.Done()
		booking.RunReconciler(cleanupCtx, bookings, booking.ReconcileInterval, booking.ReconcileBatchSize, time.Now, logger,
			func() { taskSucceeded(telemetry.TaskBookingReconciler) })
	}()
	if err := startRelay(cleanupCtx, &wg, pool, cfg.KafkaBrokers, logger); err != nil {
		return err
	}

	if cfg.MetricsPort != "" {
		stopMetrics, err := telemetry.Serve(cfg.MetricsPort, reg, nil, logger)
		if err != nil {
			return err
		}
		defer stopMetrics()
	}

	ln, err := net.Listen("tcp", ":"+cfg.Port) //nolint:gosec // G102: in its container the API must listen on every interface
	if err != nil {
		return err
	}
	handler := httpapi.NewRouter(httpapi.Deps{
		Logger: logger,
		DB:     pool,
		Hotels: hotels,

		Auth:          auth.Service{Repository: accounts, Hasher: hasher},
		CookieSecure:  cfg.CookieSecure,
		SignInLimit:   httpapi.NewSignInLimit(),
		SignUpLimit:   httpapi.NewSignUpLimit(),
		ExposureLimit: httpapi.NewExposureLimit(),

		Holds:    holds,
		Bookings: bookings,

		Experiments: experiment.NewRepository(pool),

		Telemetry: telemetry.HTTPRequests(reg, tracing),
	})
	return server.Serve(ctx, ln, handler, cfg.ShutdownTimeout, logger)
}

// newHotels returns hotel search and detail on pool, with spec 013's search
// cache in front when addr (REDIS_ADDR) is set. searchChanged tells the cache
// about a write; it is nil without a cache. onLookup counts cache lookups, and
// tp traces calls to Redis. newHotels never waits for Redis (R10).
func newHotels(pool *pgxpool.Pool, addr string, onLookup func(string), tp trace.TracerProvider, logger *slog.Logger) (hotels httpapi.Hotels, searchChanged func(context.Context, []string), closeCache func(), err error) {
	repo := hotel.NewRepository(pool)
	if addr == "" {
		logger.Warn("search cache disabled")
		return repo, nil, func() {}, nil
	}
	cache := searchcache.New(addr, repo, logger)
	cache.OnLookup = onLookup
	if err := cache.Trace(tp); err != nil {
		return nil, nil, nil, err
	}
	return cache, cache.SearchChanged, func() { _ = cache.Close() }, nil
}

// startRelay runs spec 012's outbox relay on wg until ctx is done. Without
// brokers (KAFKA_BROKERS unset) it starts nothing and says so once (R16).
func startRelay(ctx context.Context, wg *sync.WaitGroup, pool *pgxpool.Pool, brokers []string, logger *slog.Logger) error {
	if len(brokers) == 0 {
		logger.Warn("outbox relay disabled")
		return nil
	}
	pub, err := outbox.NewKafkaPublisher(brokers, events.Topic, logger)
	if err != nil {
		return err
	}
	relay := &outbox.Relay{Pool: pool, Publisher: pub, Logger: logger}
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer pub.Close()
		relay.Run(ctx)
	}()
	return nil
}
