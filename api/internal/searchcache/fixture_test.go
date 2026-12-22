package searchcache

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/artaro/roomlock/api/internal/hotel"
)

// These tests need a Redis in TEST_REDIS_ADDR (CI always sets it) and share it
// with other packages, so each test uses its own random city and none runs
// FLUSHDB (spec 013 section 8). Tests that break Redis use their own listener
// or proxy, never the shared one.

// slow replaces the 50 ms limit where a slow machine must not turn a cache
// miss into a fallback to Postgres.
const slow = 10 * time.Second

func redisAddr(t *testing.T) string {
	t.Helper()
	addr := os.Getenv("TEST_REDIS_ADDR")
	if addr == "" {
		if os.Getenv("REDIS_REQUIRED") == "1" {
			t.Fatal("REDIS_REQUIRED=1 but TEST_REDIS_ADDR is not set")
		}
		t.Skip("TEST_REDIS_ADDR not set")
	}
	return addr
}

func testCache(t *testing.T, addr string, hotels Hotels, limit time.Duration) (*Cache, *logBuffer) {
	t.Helper()
	logs := &logBuffer{}
	c := newCache(addr, hotels, slog.New(slog.NewJSONHandler(logs, nil)), limit)
	t.Cleanup(func() { _ = c.Close() })
	return c, logs
}

func randomCity() string { return "City-" + rand.Text() }

func search(city string) hotel.SearchParams {
	in := time.Date(2031, 3, 1, 0, 0, 0, 0, time.UTC)
	return hotel.SearchParams{City: city, CheckIn: in, CheckOut: in.AddDate(0, 0, 2), Guests: 2, Sort: hotel.SortRating, Limit: 20}
}

func keyOf(t *testing.T, p hotel.SearchParams) string {
	t.Helper()
	city, ok := cacheableCity(p.City)
	if !ok {
		t.Fatalf("city %q is not cacheable", p.City)
	}
	return pageKey(city, p)
}

func mustSearch(t *testing.T, c *Cache, p hotel.SearchParams) []hotel.Result {
	t.Helper()
	rows, err := c.Search(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

// fakeHotels stands in for Postgres. search gets the number of the query,
// counted from 1.
type fakeHotels struct {
	search func(ctx context.Context, n int) ([]hotel.Result, error)

	mu sync.Mutex
	n  int
}

func (f *fakeHotels) Search(ctx context.Context, _ hotel.SearchParams) ([]hotel.Result, error) {
	f.mu.Lock()
	f.n++
	n := f.n
	f.mu.Unlock()
	return f.search(ctx, n)
}

func (f *fakeHotels) Detail(context.Context, int64, hotel.DetailParams) (hotel.HotelDetail, error) {
	return hotel.HotelDetail{}, nil
}

func (f *fakeHotels) queries() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.n
}

func oneHotel() []hotel.Result {
	return []hotel.Result{{ID: 1, Name: "Hotel", FromPrice: "100.00", SortKey: "-8.0"}}
}

func alwaysOneHotel(context.Context, int) ([]hotel.Result, error) { return oneHotel(), nil }

// commandLog is a go-redis hook that records the names of finished commands.
type commandLog struct {
	mu    sync.Mutex
	names []string
}

func (l *commandLog) DialHook(next redis.DialHook) redis.DialHook { return next }

func (l *commandLog) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		err := next(ctx, cmd)
		l.mu.Lock()
		l.names = append(l.names, cmd.Name())
		l.mu.Unlock()
		return err
	}
}

func (l *commandLog) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}

func (l *commandLog) count(name string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, x := range l.names {
		if name == "" || x == name {
			n++
		}
	}
	return n
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(slow)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

// logBuffer collects JSON log lines.
type logBuffer struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

// levels returns the level of each line, in order.
func (b *logBuffer) levels(t *testing.T) []string {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	levels := []string{}
	for line := range strings.Lines(b.buf.String()) {
		var l struct{ Level string }
		if err := json.Unmarshal([]byte(line), &l); err != nil {
			t.Fatal(err)
		}
		levels = append(levels, l.Level)
	}
	return levels
}

// connSet closes a listener's connections when it goes down.
type connSet struct {
	mu    sync.Mutex
	conns []net.Conn
}

func (s *connSet) add(c net.Conn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.conns = append(s.conns, c)
}

func (s *connSet) closeAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.conns {
		_ = c.Close()
	}
	s.conns = nil
}

// serve accepts connections on ln until the test ends.
func serve(t *testing.T, ln net.Listener, handle func(net.Conn)) *connSet {
	t.Helper()
	conns := &connSet{}
	t.Cleanup(func() {
		_ = ln.Close()
		conns.closeAll()
	})
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			conns.add(c)
			go handle(c)
		}
	}()
	return conns
}

func listen(t *testing.T, addr string) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	return ln
}

// closedPort returns an address that refuses connections.
func closedPort(t *testing.T) string {
	t.Helper()
	ln := listen(t, "127.0.0.1:0")
	_ = ln.Close()
	return ln.Addr().String()
}

// brokenRedis answers each command with reply(name); "" means never.
func brokenRedis(t *testing.T, reply func(name string) string) string {
	t.Helper()
	ln := listen(t, "127.0.0.1:0")
	serve(t, ln, func(c net.Conn) {
		r := bufio.NewReader(c)
		for {
			name, err := readCommand(r)
			if err != nil {
				return
			}
			if s := reply(name); s != "" {
				_, _ = io.WriteString(c, s)
			}
		}
	})
	return ln.Addr().String()
}

// readCommand reads one command (*2 $3 GET $1 k) and returns its name.
func readCommand(r *bufio.Reader) (string, error) {
	number := func() (int, error) {
		line, err := r.ReadString('\n')
		if err != nil {
			return 0, err
		}
		return strconv.Atoi(strings.TrimSpace(line[1:]))
	}
	args, err := number()
	if err != nil {
		return "", err
	}
	name := ""
	for i := range args {
		size, err := number()
		if err != nil {
			return "", err
		}
		arg := make([]byte, size+2) // with its \r\n
		if _, err := io.ReadFull(r, arg); err != nil {
			return "", err
		}
		if i == 0 {
			name = strings.ToLower(string(arg[:size]))
		}
	}
	return name, nil
}

// proxy forwards to the shared Redis and can go down and come back on the same
// address.
type proxy struct {
	t      *testing.T
	target string
	addr   string
	ln     net.Listener
	conns  *connSet
}

func newProxy(t *testing.T) *proxy {
	t.Helper()
	p := &proxy{t: t, target: redisAddr(t), addr: "127.0.0.1:0"}
	p.up()
	return p
}

func (p *proxy) up() {
	p.t.Helper()
	p.ln = listen(p.t, p.addr)
	p.addr = p.ln.Addr().String()
	p.conns = serve(p.t, p.ln, func(c net.Conn) {
		defer func() { _ = c.Close() }()
		up, err := net.Dial("tcp", p.target)
		if err != nil {
			return
		}
		defer func() { _ = up.Close() }()
		go func() {
			_, _ = io.Copy(up, c)
			_ = up.Close() // ends the copy below
		}()
		_, _ = io.Copy(c, up)
	})
}

func (p *proxy) down() {
	_ = p.ln.Close()
	p.conns.closeAll()
}
