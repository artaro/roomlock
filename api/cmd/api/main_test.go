package main

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"
)

// Spec 012 R16: with KAFKA_BROKERS unset the API starts no relay and logs
// "outbox relay disabled" once, as a warning.
func TestAPI_R16_NoBrokersNoRelay(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))
	var wg sync.WaitGroup
	// A nil pool: starting a relay would need it, so this also shows none starts.
	if err := startRelay(context.Background(), &wg, nil, nil, logger); err != nil {
		t.Fatal(err)
	}
	wg.Wait() // returns at once: nothing was added

	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 1 {
		t.Fatalf("log lines: %q, want one", lines)
	}
	var line struct{ Level, Msg string }
	if err := json.Unmarshal([]byte(lines[0]), &line); err != nil {
		t.Fatal(err)
	}
	if line.Level != "WARN" || line.Msg != "outbox relay disabled" {
		t.Errorf("log line %+v, want WARN outbox relay disabled", line)
	}
}

// logBuffer collects the log of a running API.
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

// logLine is one decoded log line.
type logLine struct {
	Level, Msg, Addr string
	RequestID        string `json:"request_id"`
}

// lines returns the whole lines with message msg.
func (b *logBuffer) lines(t *testing.T, msg string) []logLine {
	t.Helper()
	var found []logLine
	for text := range strings.Lines(b.String()) { // slog writes one whole line at a time
		var l logLine
		if err := json.Unmarshal([]byte(text), &l); err != nil {
			t.Fatalf("log line %q: %v", text, err)
		}
		if l.Msg == msg {
			found = append(found, l)
		}
	}
	return found
}

// ownDatabase creates an empty database for one test and returns a connection
// to it and its URL. run also starts the background jobs, which in the shared
// database would expire other tests' holds and settle their bookings.
func ownDatabase(t *testing.T) (*pgx.Conn, string) {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close(ctx) })
	name := fmt.Sprintf("roomlock_api_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)"); err != nil {
			t.Error(err)
		}
	})
	cfg := admin.Config()
	own := fmt.Sprintf("host=%s port=%d user=%s password='%s' dbname=%s sslmode=disable",
		cfg.Host, cfg.Port, cfg.User, cfg.Password, name)
	conn, err := pgx.Connect(ctx, own)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(ctx) })
	return conn, own
}

// migrate creates the schema in a test's own database.
func migrate(t *testing.T, conn *pgx.Conn) {
	t.Helper()
	// A release runs these tests on a newer version's schema (spec 017 R10).
	dir := cmp.Or(os.Getenv("TEST_MIGRATIONS_DIR"), "../../migrations")
	migrations, err := filepath.Glob(filepath.Join(dir, "*.up.sql")) // sorted
	if err != nil || len(migrations) == 0 {
		t.Fatalf("migrations: %v, %v", migrations, err)
	}
	for _, file := range migrations {
		sql, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Exec(context.Background(), string(sql)); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
	}
}

// apiProcess is a whole running API.
type apiProcess struct {
	url  string
	logs *logBuffer
	stop func() // cancels its context and waits for run to return; the test's end does it too
}

// runAPI runs the whole API until the test ends or stop is called. Tests set
// the variables of spec 014 themselves.
func runAPI(t *testing.T, databaseURL, redisAddr, kafkaBrokers string) *apiProcess {
	t.Helper()
	t.Setenv("DATABASE_URL", databaseURL)
	t.Setenv("PORT", "0")
	t.Setenv("KAFKA_BROKERS", kafkaBrokers)
	t.Setenv("REDIS_ADDR", redisAddr)
	ctx, cancel := context.WithCancel(context.Background())
	logs := &logBuffer{}
	stopped := make(chan error, 1)
	go func() { stopped <- run(ctx, slog.New(slog.NewJSONHandler(logs, nil))) }()

	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(time.Millisecond) {
		if listening := logs.lines(t, "api listening"); len(listening) > 0 {
			stop := sync.OnceFunc(func() {
				cancel()
				if err := <-stopped; err != nil {
					t.Errorf("the API stopped with %v", err)
				}
			})
			t.Cleanup(stop)
			_, port, err := net.SplitHostPort(listening[0].Addr)
			if err != nil {
				t.Fatal(err)
			}
			return &apiProcess{url: "http://127.0.0.1:" + port, logs: logs, stop: stop}
		}
		select {
		case err := <-stopped:
			cancel()
			t.Fatalf("the API stopped: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			cancel()
			t.Fatal("the API isn't listening after 30 s")
		}
	}
}

// startAPI runs the whole API without Kafka. It returns its URL and how many
// "search cache disabled" warnings it logged before it listened.
func startAPI(t *testing.T, databaseURL, redisAddr string) (baseURL string, warnings int) {
	t.Helper()
	api := runAPI(t, databaseURL, redisAddr, "")
	for _, l := range api.logs.lines(t, "search cache disabled") {
		if l.Level == "WARN" {
			warnings++
		}
	}
	return api.url, warnings
}

// Spec 013 R10: the whole API starts and answers without REDIS_ADDR, with one
// warning, and with a Redis that can't be reached.
func TestAPI_R10_StartsWithoutRedis(t *testing.T) {
	_, databaseURL := ownDatabase(t)
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	unreachable := closed.Addr().String()
	_ = closed.Close()

	for _, c := range []struct {
		name, redisAddr string
		warnings        int
	}{
		{"no REDIS_ADDR", "", 1},
		{"unreachable", unreachable, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			baseURL, warnings := startAPI(t, databaseURL, c.redisAddr)
			if warnings != c.warnings {
				t.Errorf("%d \"search cache disabled\" warnings, want %d", warnings, c.warnings)
			}
			res, err := http.Get(baseURL + "/readyz")
			if err != nil {
				t.Fatal(err)
			}
			_ = res.Body.Close()
			if res.StatusCode != http.StatusOK {
				t.Errorf("/readyz: %d, want 200", res.StatusCode)
			}
		})
	}
}

// Spec 013 R4: in the API as it ships, holds and bookings both report to the
// search cache. What they report is tested in internal/searchcache.
func TestAPI_R4_WritesReachTheCache(t *testing.T) {
	addr := redisAddr(t)
	conn, databaseURL := ownDatabase(t)
	ctx := context.Background()
	migrate(t, conn)
	city := "city-" + strings.ToLower(rand.Text())
	var roomType int64
	if err := conn.QueryRow(ctx, `
		WITH h AS (
			INSERT INTO hotels (name, city, stars) VALUES ('Hotel', $1, 4) RETURNING id
		), rt AS (
			INSERT INTO room_types (hotel_id, name, capacity, base_price)
			SELECT id, 'Room', 2, 100 FROM h RETURNING id
		), nights AS (
			INSERT INTO inventory (room_type_id, night, total, price) SELECT id, '2031-03-01', 1, 100 FROM rt
		)
		SELECT id FROM rt`, city).Scan(&roomType); err != nil {
		t.Fatal(err)
	}

	rdb := redis.NewClient(&redis.Options{Addr: addr})
	t.Cleanup(func() { _ = rdb.Close() })
	version := func() string {
		t.Helper()
		v, err := rdb.Get(ctx, "search:city:"+city).Result()
		if err != nil && !errors.Is(err, redis.Nil) {
			t.Fatal(err)
		}
		return v
	}

	baseURL, _ := startAPI(t, databaseURL, addr)
	var session *http.Cookie
	post := func(path, body string) int64 {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, baseURL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", rand.Text())
		if session != nil {
			req.AddCookie(session)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		var got struct{ Data struct{ ID int64 } }
		if err := json.NewDecoder(res.Body).Decode(&got); err != nil || res.StatusCode >= 300 {
			t.Fatalf("POST %s: %d, %v", path, res.StatusCode, err)
		}
		for _, c := range res.Cookies() {
			session = c
		}
		return got.Data.ID
	}
	post("/auth/signup", `{"email":"guest@cache.test","password":"correct horse battery"}`)

	// A slow machine can miss the 50 ms limit of a Redis call, so each write
	// gets 5 chances.
	holdReports, bookingReports := false, false
	for i := 0; i < 5 && (!holdReports || !bookingReports); i++ {
		before := version()
		id := post("/holds", fmt.Sprintf(`{"roomTypeId":%d,"checkIn":"2031-03-01","checkOut":"2031-03-02","guests":2}`, roomType))
		held := version()
		holdReports = holdReports || held != before
		id = post("/bookings", fmt.Sprintf(`{"holdId":%d,"paymentMethod":"pm_card_ok"}`, id))
		booked := version()
		post(fmt.Sprintf("/bookings/%d/cancel", id), "")
		bookingReports = bookingReports || version() != booked
	}
	if !holdReports || !bookingReports {
		t.Errorf("reached the cache: holds %v, bookings %v; want both", holdReports, bookingReports)
	}
}
