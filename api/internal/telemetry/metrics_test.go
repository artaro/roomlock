package telemetry

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/artaro/roomlock/api/internal/telemetry/telemetrytest"
)

func quietLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func listen(t *testing.T) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	return ln
}

// Spec 014 R4: the pool's connections and waits.
func TestMetrics_R4_DBPool(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	reg := prometheus.NewRegistry()
	RegisterPool(reg, pool)
	const (
		acquired = `roomlock_db_pool_connections{state="acquired"}`
		idle     = `roomlock_db_pool_connections{state="idle"}`
		limit    = `roomlock_db_pool_connections{state="max"}`
		waits    = "roomlock_db_pool_waits_total"
		seconds  = "roomlock_db_pool_wait_seconds_total"
	)
	telemetrytest.Scrape(t, reg).Want(t, telemetrytest.Samples{acquired: 0, limit: 1, waits: 0, seconds: 0})

	conn, err := pool.Acquire(ctx) // the first query waits for the connection to open
	if err != nil {
		t.Fatal(err)
	}
	opened := telemetrytest.Scrape(t, reg)
	opened.Want(t, telemetrytest.Samples{acquired: 1, idle: 0, limit: 1, waits: 1})

	const held = 50 * time.Millisecond
	time.AfterFunc(held, conn.Release)
	if conn, err = pool.Acquire(ctx); err != nil { // waits for the release
		t.Fatal(err)
	}
	conn.Release()
	after := telemetrytest.Scrape(t, reg)
	after.Want(t, telemetrytest.Samples{limit: 1, waits: 2})
	if waited := after[seconds] - opened[seconds]; waited < held.Seconds()/2 || waited > 10 {
		t.Errorf("waited %v s, want about %v", waited, held)
	}
}

// Spec 014 R5: without Postgres a scrape still answers within 3 seconds, with
// every metric but the outbox gauges.
func TestMetrics_R5_ScrapeWithoutPostgres(t *testing.T) {
	closed := listen(t)
	_ = closed.Close()
	silent := listen(t) // accepts connections in its backlog and never answers
	for name, addr := range map[string]string{
		"closed port": closed.Addr().String(), "never answers": silent.Addr().String(),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			pool, err := pgxpool.New(context.Background(), "postgres://roomlock@"+addr+"/roomlock?sslmode=disable")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(pool.Close)
			reg := prometheus.NewRegistry()
			RegisterPool(reg, pool)
			RegisterOutbox(reg, pool, quietLogger())
			CacheLookups(reg)
			TaskSuccess(reg)

			free := listen(t)
			_, port, _ := net.SplitHostPort(free.Addr().String())
			_ = free.Close()
			stop, err := Serve(port, reg, nil, quietLogger())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(stop)

			start := time.Now()
			res, err := http.Get("http://127.0.0.1:" + port + "/metrics")
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = res.Body.Close() }()
			samples := telemetrytest.Parse(t, res.Body)
			if took := time.Since(start); res.StatusCode != http.StatusOK || took > 3*time.Second {
				t.Errorf("scrape: %d after %v, want 200 within 3 s", res.StatusCode, took)
			}
			if len(samples) != 5+4+2 { // pool, cache lookups, tasks
				t.Errorf("%d series, want 11: %v", len(samples), samples)
			}
			for series := range samples {
				if strings.Contains(series, "outbox") {
					t.Errorf("%s is present without Postgres", series)
				}
			}
		})
	}
}
