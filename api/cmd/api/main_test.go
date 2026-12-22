package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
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

// logLine is one decoded log line of a running API.
type logLine struct{ Level, Msg, Addr string }

// lineWriter sends each log line to a channel.
type lineWriter chan logLine

func (w lineWriter) Write(p []byte) (int, error) { // slog writes one whole line at a time
	var l logLine
	if err := json.Unmarshal(p, &l); err != nil {
		return 0, err
	}
	w <- l
	return len(p), nil
}

// Spec 013 R10: the whole API starts and answers without REDIS_ADDR, with one
// warning, and with a Redis that can't be reached.
//
// It runs on an empty database of its own: run also starts the background jobs,
// which would expire other tests' holds and settle their bookings.
func TestAPI_R10_StartsWithoutRedis(t *testing.T) {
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
	name := fmt.Sprintf("roomlock_r10_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)"); err != nil {
			t.Error(err)
		}
	})
	own := admin.Config()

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
			t.Setenv("DATABASE_URL", fmt.Sprintf("host=%s port=%d user=%s password='%s' dbname=%s sslmode=disable",
				own.Host, own.Port, own.User, own.Password, name))
			t.Setenv("PORT", "0")
			t.Setenv("KAFKA_BROKERS", "")
			t.Setenv("REDIS_ADDR", c.redisAddr)
			runCtx, stop := context.WithCancel(ctx)
			defer stop()
			lines := make(lineWriter, 1000)
			stopped := make(chan error, 1)
			go func() { stopped <- run(runCtx, slog.New(slog.NewJSONHandler(lines, nil))) }()

			warnings := 0
			timeout := time.After(30 * time.Second)
			for addr := ""; addr == ""; {
				select {
				case l := <-lines:
					if l.Msg == "search cache disabled" && l.Level == "WARN" {
						warnings++
					}
					if l.Msg == "api listening" {
						addr = l.Addr
					}
				case err := <-stopped:
					t.Fatalf("the API stopped: %v", err)
				case <-timeout:
					t.Fatal("the API isn't listening after 30 s")
				}
				if addr == "" {
					continue
				}
				_, port, err := net.SplitHostPort(addr)
				if err != nil {
					t.Fatal(err)
				}
				res, err := http.Get("http://127.0.0.1:" + port + "/readyz")
				if err != nil {
					t.Fatal(err)
				}
				_ = res.Body.Close()
				if res.StatusCode != http.StatusOK {
					t.Errorf("/readyz: %d, want 200", res.StatusCode)
				}
			}
			if warnings != c.warnings {
				t.Errorf("%d \"search cache disabled\" warnings, want %d", warnings, c.warnings)
			}
			stop()
			if err := <-stopped; err != nil {
				t.Errorf("the API stopped with %v", err)
			}
		})
	}
}
