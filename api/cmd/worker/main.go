// Command worker runs the event consumers: spec 012's email consumer (the
// fake mailbox in sent_emails) and analytics consumer (booking_daily_stats),
// and spec 015's experiments consumer (visitor_bookings). It also runs the
// hourly processed_events cleanup.
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/artaro/roomlock/api/events"
	"github.com/artaro/roomlock/api/internal/config"
	"github.com/artaro/roomlock/api/internal/consumer"
	"github.com/artaro/roomlock/api/internal/db"
	"github.com/artaro/roomlock/api/internal/telemetry"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, logger, consumers()); err != nil {
		logger.Error("worker stopped", "err", err)
		os.Exit(1)
	}
}

func consumers() []*consumer.Consumer {
	return []*consumer.Consumer{
		{Name: consumer.NameEmail, Effect: consumer.EmailEffect(consumer.PostgresMailer{})},
		{Name: consumer.NameAnalytics, Effect: consumer.AnalyticsEffect},
		{Name: consumer.NameExperiments, Effect: consumer.ExperimentsEffect},
	}
}

func run(ctx context.Context, logger *slog.Logger, consumers []*consumer.Consumer) error {
	cfg, err := config.LoadWorker()
	if err != nil {
		return err
	}

	// Spec 014. Deferred first, so the last spans are sent after everything
	// below has stopped (R13).
	logger = slog.New(telemetry.LogHandler(logger.Handler()))
	tracing, flushTraces, err := telemetry.StartTracing("worker", cfg.TraceEndpoint, logger)
	if err != nil {
		return err
	}
	defer flushTraces(ctx)

	connectCtx, cancelConnect := context.WithTimeout(ctx, 20*time.Second)
	pool, err := db.Connect(connectCtx, cfg.DatabaseURL, telemetry.PostgresTracer(tracing))
	cancelConnect()
	if err != nil {
		return err
	}
	defer pool.Close()

	reg := prometheus.NewRegistry() // spec 014
	telemetry.RegisterPool(reg, pool)
	telemetry.RegisterJobs(reg, pool, logger)
	onEvent := telemetry.ConsumerEvents(reg, consumer.NameEmail, consumer.NameAnalytics, consumer.NameExperiments)
	groups := map[string]string{
		consumer.NameEmail: consumer.GroupEmail, consumer.NameAnalytics: consumer.GroupAnalytics,
		consumer.NameExperiments: consumer.GroupExperiments,
	}
	for _, c := range consumers {
		cl, err := consumer.NewClient(cfg.KafkaBrokers, events.Topic, groups[c.Name])
		if err != nil {
			return err
		}
		defer cl.Close() // leaves the group; runs after the goroutines below stop
		c.Client, c.Pool, c.Logger, c.OnEvent, c.Tracing = cl, pool, logger, onEvent, tracing
	}
	if cfg.MetricsPort != "" {
		stopMetrics, err := telemetry.Serve(cfg.MetricsPort, reg, consumer.Healthz(consumers...), logger)
		if err != nil {
			return err
		}
		defer stopMetrics()
	}

	// Defers run last-in first-out: wait for the goroutines, then close the
	// clients, then the pool.
	var wg sync.WaitGroup
	defer wg.Wait()
	for _, c := range consumers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c.Run(ctx)
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		consumer.RunCleanup(ctx, pool, consumer.CleanupInterval, logger)
	}()
	logger.Info("worker started", "topic", events.Topic)
	<-ctx.Done()
	logger.Info("worker stopping")
	return nil
}
