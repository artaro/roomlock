package main

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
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

// Spec 014 R1, R6: the whole worker serves /metrics and /healthz on
// METRICS_PORT, and an event moves both consumers' metrics.
func TestWorker_R1_ServesMetrics(t *testing.T) {
	databaseURL := tablelessDatabase(t)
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
	t.Setenv("DATABASE_URL", databaseURL)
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
		event       = `{"eventId":"8f0d6c5e-2a7b-4c1e-9d43-0b6f5a1c2e77","type":"booking.confirmed","version":1,
			"occurredAt":"2026-12-18T10:48:21Z","bookingId":3,"userId":2,"hotelId":17,"hotelName":"Hotel","roomTypeId":49,
			"roomTypeName":"Room","checkIn":"2026-12-28","checkOut":"2026-12-30","nights":2,"guests":1,"totalPrice":"4284.00",
			"currency":"THB","freeCancellation":true,"refundAmount":null}`
	)
	databaseURL := tablelessDatabase(t) // so both consumers fail to apply the event, and are stopped while they wait
	// exit runs a worker until both consumers have tried the event, and returns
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
		if err := producer.ProduceSync(context.Background(), &kgo.Record{Topic: events.Topic, Value: []byte(event),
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
		go func() { stopped <- run(ctx, slog.New(slog.NewJSONHandler(logs, nil))) }()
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
		for deadline := time.Now().Add(30 * time.Second); !tried("email") || !tried("analytics"); time.Sleep(10 * time.Millisecond) {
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
	for _, consumer := range []string{"email", "analytics"} {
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
