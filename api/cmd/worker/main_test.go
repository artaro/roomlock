package main

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kfake"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/artaro/roomlock/api/events"
	"github.com/artaro/roomlock/api/internal/telemetry/telemetrytest"
)

// Spec 012 R16: the worker requires KAFKA_BROKERS, checks it after
// DATABASE_URL and ignores the API's variables. main exits with status 1 on any
// error that run returns.
func TestWorker_R16_RequiresKafkaBrokers(t *testing.T) {
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	for _, c := range []struct {
		name, db, brokers string
		unsetBrokers      bool
		want              string
	}{
		{name: "unset", db: "postgres://x", unsetBrokers: true, want: "KAFKA_BROKERS is required"},
		{name: "empty", db: "postgres://x", brokers: "", want: "KAFKA_BROKERS is required"},
		{name: "whitespace only", db: "postgres://x", brokers: "   ", want: "KAFKA_BROKERS must not contain whitespace"},
		{name: "bad entry", db: "postgres://x", brokers: "redpanda", want: `KAFKA_BROKERS entry "redpanda"`},
		{name: "both missing", db: "", unsetBrokers: true, want: "DATABASE_URL is required"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("DATABASE_URL", c.db)
			t.Setenv("KAFKA_BROKERS", c.brokers)
			if c.unsetBrokers {
				if err := os.Unsetenv("KAFKA_BROKERS"); err != nil {
					t.Fatal(err)
				}
			}
			// The API's variables must not matter to the worker.
			t.Setenv("COOKIE_SECURE", "not-a-bool")
			t.Setenv("PORT", "x")
			err := run(context.Background(), logger)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("run: %v, want an error containing %q", err, c.want)
			}
		})
	}
}

// Spec 014 R1, R6: the whole worker serves /metrics and /healthz on
// METRICS_PORT, and an event moves both consumers' metrics.
func TestWorker_R1_ServesMetrics(t *testing.T) {
	databaseURL, err := url.Parse(os.Getenv("TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	if databaseURL.Host == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	databaseURL.Path = "/postgres" // no tables: the worker's cleanup can't touch other tests' rows
	cluster, err := kfake.NewCluster(kfake.NumBrokers(1), kfake.SeedTopics(1, events.Topic))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cluster.Close)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_ = ln.Close()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	t.Setenv("DATABASE_URL", databaseURL.String())
	t.Setenv("KAFKA_BROKERS", strings.Join(cluster.ListenAddrs(), ","))
	t.Setenv("METRICS_PORT", port)

	ctx, stop := context.WithCancel(context.Background())
	stopped := make(chan error, 1)
	go func() { stopped <- run(ctx, slog.New(slog.NewJSONHandler(io.Discard, nil))) }()
	t.Cleanup(func() {
		stop()
		if err := <-stopped; err != nil {
			t.Errorf("the worker stopped with %v", err)
		}
	})
	base := "http://127.0.0.1:" + port
	deadline := time.Now().Add(30 * time.Second)
	for {
		res, err := http.Get(base + "/healthz")
		if err == nil {
			_ = res.Body.Close()
			if res.StatusCode != http.StatusOK {
				t.Fatalf("/healthz: %d, want 200", res.StatusCode)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no metrics port after 30 s: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	scrape := func() telemetrytest.Samples {
		t.Helper()
		res, err := http.Get(base + "/metrics")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		if res.StatusCode != http.StatusOK {
			t.Fatalf("/metrics: %d, want 200", res.StatusCode)
		}
		return telemetrytest.Parse(t, res.Body)
	}
	const (
		email     = `roomlock_consumer_events_total{consumer="email",result="skipped"}`
		analytics = `roomlock_consumer_events_total{consumer="analytics",result="skipped"}`
	)
	got := scrape()
	got.Want(t, telemetrytest.Samples{email: 0, analytics: 0})
	if got[`roomlock_db_pool_connections{state="max"}`] == 0 {
		t.Error("the pool isn't reported")
	}

	producer, err := kgo.NewClient(kgo.SeedBrokers(cluster.ListenAddrs()...))
	if err != nil {
		t.Fatal(err)
	}
	defer producer.Close()
	if err := producer.ProduceSync(ctx, &kgo.Record{Topic: events.Topic, Value: []byte("{")}).FirstErr(); err != nil {
		t.Fatal(err)
	}
	for got = scrape(); got[email] != 1 || got[analytics] != 1; got = scrape() {
		if time.Now().After(deadline) {
			t.Fatalf("skipped: email %v, analytics %v; want 1 and 1", got[email], got[analytics])
		}
		time.Sleep(10 * time.Millisecond)
	}
}
