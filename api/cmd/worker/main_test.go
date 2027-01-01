package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kfake"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/artaro/roomlock/api/events"
	"github.com/artaro/roomlock/api/internal/consumer"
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
			err := run(context.Background(), logger, consumers())
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("run: %v, want an error containing %q", err, c.want)
			}
		})
	}
}

// tablelessDatabase returns the URL of a database without tables, so that the
// worker's cleanup can't touch other tests' rows, or skips the test.
func tablelessDatabase(t *testing.T) string {
	t.Helper()
	databaseURL, err := url.Parse(os.Getenv("TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	if databaseURL.Host == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	databaseURL.Path = "/postgres"
	return databaseURL.String()
}

// startWorker runs the whole worker until the test ends, waits until it is
// healthy and returns the address of its metrics port.
func startWorker(t *testing.T, databaseURL string, cluster *kfake.Cluster, consumers []*consumer.Consumer) (base string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_ = ln.Close()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	t.Setenv("DATABASE_URL", databaseURL)
	t.Setenv("KAFKA_BROKERS", strings.Join(cluster.ListenAddrs(), ","))
	t.Setenv("METRICS_PORT", port)

	ctx, stop := context.WithCancel(context.Background())
	stopped := make(chan error, 1)
	go func() { stopped <- run(ctx, slog.New(slog.NewJSONHandler(io.Discard, nil)), consumers) }()
	t.Cleanup(func() {
		stop()
		if err := <-stopped; err != nil {
			t.Errorf("the worker stopped with %v", err)
		}
	})
	base = "http://127.0.0.1:" + port
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if code, _ := healthz(base); code == http.StatusOK {
			return base
		} else if code != 0 {
			t.Fatalf("/healthz: %d, want 200", code)
		}
		if time.Now().After(deadline) {
			t.Fatal("no metrics port after 30 s")
		}
	}
}

// healthz returns the worker's answer, or 0 when there is none.
func healthz(base string) (code int, body string) {
	res, err := http.Get(base + "/healthz")
	if err != nil {
		return 0, ""
	}
	defer func() { _ = res.Body.Close() }()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

// Spec 014 R1, R6: the whole worker serves /metrics and /healthz on
// METRICS_PORT, and an event moves each consumer's metrics. Each one
// commits in its own group, which spec 014's lag alert names. The worker also
// reports the scheduled jobs (spec 017 R16).
func TestWorker_R1_ServesMetrics(t *testing.T) {
	ctx := context.Background()
	server := tablelessDatabase(t)
	exec := func(databaseURL, sql string) {
		t.Helper()
		conn, err := pgx.Connect(ctx, databaseURL)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = conn.Close(ctx) }()
		if _, err := conn.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	// A database of its own, so that a second run doesn't find the first one's table.
	exec(server, `DROP DATABASE IF EXISTS worker_metrics_test WITH (FORCE)`)
	exec(server, `CREATE DATABASE worker_metrics_test`)
	t.Cleanup(func() { exec(server, `DROP DATABASE worker_metrics_test WITH (FORCE)`) })
	own, err := url.Parse(server)
	if err != nil {
		t.Fatal(err)
	}
	own.Path = "/worker_metrics_test"
	databaseURL := own.String()
	exec(databaseURL, `CREATE TABLE job_runs AS SELECT 'daily' AS job, to_timestamp(1234) AS last_success_at`)
	cluster, err := kfake.NewCluster(kfake.NumBrokers(1), kfake.SeedTopics(1, events.Topic))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cluster.Close)
	base := startWorker(t, databaseURL, cluster, consumers())
	deadline := time.Now().Add(30 * time.Second)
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
		visitors  = `roomlock_consumer_events_total{consumer="experiments",result="skipped"}`
	)
	got := scrape()
	got.Want(t, telemetrytest.Samples{email: 0, analytics: 0, visitors: 0, `roomlock_job_last_success_timestamp_seconds{name="daily"}`: 1234})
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
	for got = scrape(); got[email] != 1 || got[analytics] != 1 || got[visitors] != 1; got = scrape() {
		if time.Now().After(deadline) {
			t.Fatalf("skipped: email %v, analytics %v, experiments %v; want 1 each", got[email], got[analytics], got[visitors])
		}
		time.Sleep(10 * time.Millisecond)
	}
	admin := kadm.NewClient(producer)
	for _, group := range []string{"roomlock-email", "roomlock-analytics", "roomlock-experiments"} {
		for {
			offsets, err := admin.FetchOffsets(ctx, group)
			if o, ok := offsets.Lookup(events.Topic, 0); err == nil && ok && o.At == 1 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("group %s didn't commit the event: %+v, %v", group, offsets, err)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
}

const validEvent = `{"eventId":"8f0d6c5e-2a7b-4c1e-9d43-0b6f5a1c2e77","type":"booking.confirmed","version":1,
	"occurredAt":"2026-12-18T10:48:21Z","bookingId":3,"userId":2,"hotelId":17,"hotelName":"Hotel","roomTypeId":49,
	"roomTypeName":"Room","checkIn":"2026-12-28","checkOut":"2026-12-30","nights":2,"guests":1,"totalPrice":"4284.00",
	"currency":"THB","freeCancellation":true,"refundAmount":null}`

// Spec 015 R20: when only the experiments consumer is stuck, the whole worker's
// /healthz fails and names it. The two others can't apply the event either, but
// they keep trying, which is healthy.
func TestWorker_R20_HealthzCoversExperiments(t *testing.T) {
	// Its own database, with the one table that comes before a consumer's effect.
	ctx, server := context.Background(), tablelessDatabase(t)
	admin, err := pgx.Connect(ctx, server)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close(ctx) })
	name := fmt.Sprintf("roomlock_worker_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)"); err != nil {
			t.Error(err)
		}
	})
	own := strings.Replace(server, "/postgres?", "/"+name+"?", 1)
	conn, err := pgx.Connect(ctx, own)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(ctx) })
	if _, err := conn.Exec(ctx, `CREATE TABLE processed_events (consumer text, event_id uuid,
		processed_at timestamptz DEFAULT now(), PRIMARY KEY (consumer, event_id))`); err != nil {
		t.Fatal(err)
	}
	cluster, err := kfake.NewCluster(kfake.NumBrokers(1), kfake.SeedTopics(1, events.Topic))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cluster.Close)

	all := consumers()
	i := slices.IndexFunc(all, func(c *consumer.Consumer) bool { return c.Name == consumer.NameExperiments })
	if i < 0 {
		t.Fatal("the worker has no experiments consumer")
	}
	stuck, release := make(chan struct{}), make(chan struct{})
	all[i].Effect = func(context.Context, pgx.Tx, consumer.Event) error {
		close(stuck)
		<-release // ignores its context
		return nil
	}
	var late atomic.Bool // moves only this consumer's clock past the limit
	all[i].Clock = func() time.Time {
		if late.Load() {
			return time.Now().Add(consumer.StallLimit + time.Second)
		}
		return time.Now()
	}
	base := startWorker(t, own, cluster, all)
	t.Cleanup(func() { close(release) }) // before startWorker's own cleanup, which waits for the loop

	producer, err := kgo.NewClient(kgo.SeedBrokers(cluster.ListenAddrs()...))
	if err != nil {
		t.Fatal(err)
	}
	defer producer.Close()
	if err := producer.ProduceSync(ctx, &kgo.Record{Topic: events.Topic, Value: []byte(validEvent)}).FirstErr(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-stuck:
	case <-time.After(30 * time.Second):
		t.Fatal("the experiments consumer didn't get the event within 30 s")
	}
	if code, body := healthz(base); code != http.StatusOK {
		t.Errorf("stuck for less than a minute: %d %s, want 200", code, body)
	}
	late.Store(true)
	if code, body := healthz(base); code != http.StatusServiceUnavailable || body != "stuck: experiments\n" {
		t.Errorf("stuck for over a minute: %d %q, want 503 naming experiments", code, body)
	}
}

// logBuffer collects log lines safely from several goroutines.
type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *logBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// Spec 014 R8, R11, R13: the whole worker continues an event's trace down to
// Postgres and makes no other span. When it is told to stop, spans that wait
// are still sent, and a Tempo that hangs holds the exit up for 2 seconds at most.
func TestTelemetry_R13_FlushAfterCancel(t *testing.T) {
	const (
		callerTrace = "0af7651916cd43dd8448eb211c80319c"
		callerSpan  = "b7ad6b7169203331"
	)
	databaseURL := tablelessDatabase(t) // so every consumer fails to apply the event, and are stopped while they wait
	// exit runs a worker until every consumer has tried the event, and returns
	// how long it takes to stop. The SDK sends every 5 seconds, so spans wait.
	exit := func(endpoint string) (log string, took time.Duration) {
		cluster, err := kfake.NewCluster(kfake.NumBrokers(1), kfake.SeedTopics(1, events.Topic))
		if err != nil {
			t.Fatal(err)
		}
		defer cluster.Close()
		producer, err := kgo.NewClient(kgo.SeedBrokers(cluster.ListenAddrs()...))
		if err != nil {
			t.Fatal(err)
		}
		defer producer.Close()
		if err := producer.ProduceSync(context.Background(), &kgo.Record{Topic: events.Topic, Value: []byte(validEvent),
			Headers: []kgo.RecordHeader{{Key: "traceparent", Value: []byte("00-" + callerTrace + "-" + callerSpan + "-01")}},
		}).FirstErr(); err != nil {
			t.Fatal(err)
		}
		t.Setenv("DATABASE_URL", databaseURL)
		t.Setenv("KAFKA_BROKERS", strings.Join(cluster.ListenAddrs(), ","))
		t.Setenv("METRICS_PORT", "")
		t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", endpoint)
		ctx, stop := context.WithCancel(context.Background())
		defer stop()
		logs, stopped := &logBuffer{}, make(chan error, 1)
		go func() { stopped <- run(ctx, slog.New(slog.NewJSONHandler(logs, nil)), consumers()) }()
		tried := func(consumer string) bool {
			for line := range strings.Lines(logs.String()) {
				if strings.Contains(line, "consumer failed to apply an event") && strings.Contains(line, `"consumer":"`+consumer+`"`) {
					if !strings.Contains(line, `"request_id":"`+callerTrace+`"`) {
						t.Errorf("the line has no request ID: %s", line)
					}
					return true
				}
			}
			return false
		}
		for deadline := time.Now().Add(30 * time.Second); !tried("email") || !tried("analytics") || !tried("experiments"); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("the event wasn't tried within 30 s:\n%s", logs)
			}
		}
		start := time.Now()
		stop()
		if err := <-stopped; err != nil {
			t.Errorf("the worker stopped with %v", err)
		}
		return logs.String(), time.Since(start)
	}

	tempo := telemetrytest.NewReceiver(t)
	_, normal := exit(tempo.URL)
	spans := tempo.Spans()
	for _, consumer := range []string{"email", "analytics", "experiments"} {
		id := ""
		for _, s := range spans {
			if s.Name == consumer+" consumer" && s.ParentID == callerSpan && s.Service == "worker" {
				id = s.ID
			}
		}
		queries := 0
		for _, s := range spans {
			if id != "" && s.ParentID == id {
				queries++
			}
		}
		if queries == 0 {
			t.Errorf("no %s span under the caller's with Postgres spans under it: %+v", consumer, spans)
		}
	}
	for _, s := range spans { // the hourly cleanup ran too
		if s.TraceID != callerTrace {
			t.Errorf("span %q belongs to no event", s.Name)
		}
	}

	silent, err := net.Listen("tcp", "127.0.0.1:0") // accepts connections in its backlog and never answers
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = silent.Close() }()
	log, hanging := exit("http://" + silent.Addr().String())
	if extra := hanging - normal; extra < time.Second || extra > 2500*time.Millisecond {
		t.Errorf("a hanging Tempo held the exit up for %v, want about 2 s", extra)
	}
	if n := strings.Count(log, "traces not sent"); n != 1 {
		t.Errorf("%d lines about the lost spans, want 1", n)
	}
}
