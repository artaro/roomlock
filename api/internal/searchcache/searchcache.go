// Package searchcache answers repeated hotel searches from Redis (spec 013).
//
// Every cached page carries the version its city had before the page was read
// from Postgres. A write that changes which rooms are free gives the city a
// new version after it commits, so a page stored late by a slow search is
// never served (section 6.2). When Redis is in trouble, searches go to
// Postgres as if there were no cache (section 6.4).
package searchcache

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/redis/go-redis/extra/redisotel/v9"
	"github.com/redis/go-redis/v9"
	"github.com/redis/go-redis/v9/maintnotifications"
	"go.opentelemetry.io/otel/trace"
	"golang.org/x/sync/singleflight"

	"github.com/artaro/roomlock/api/internal/hotel"
	"github.com/artaro/roomlock/api/internal/telemetry"
)

const (
	pageTTL      = 60 * time.Second      // R3
	versionTTL   = time.Hour             // outlives every page stored before it
	opTimeout    = 50 * time.Millisecond // R8: the limit of one Redis call
	queryTimeout = 5 * time.Second       // the shared second read, query and store
	quietTime    = 5 * time.Second       // R10: Redis works again after this long without a failed call
	maxCityBytes = 100                   // R2
	cityPrefix   = "search:city:"        // + city: its version
	pagePrefix   = "search:page:v1:"     // + hash: a page; raise v1 when page or row changes shape

)

// Hotels is what the cache sits in front of: the Postgres repository.
type Hotels interface {
	Search(ctx context.Context, p hotel.SearchParams) ([]hotel.Result, error)
	Detail(ctx context.Context, id int64, p hotel.DetailParams) (hotel.HotelDetail, error)
}

// Cache answers Search from Redis when it can and from the wrapped Hotels
// when it can't. Detail always goes to the wrapped Hotels.
type Cache struct {
	Hotels
	// OnLookup is told the result of each search's first Redis read (spec 014
	// R4), as a telemetry.Lookup value. Set it before the first Search; it may be nil.
	OnLookup func(result string)

	rdb       *redis.Client
	logger    *slog.Logger
	opTimeout time.Duration
	flight    singleflight.Group
	quietTime time.Duration // see note

	mu          sync.Mutex // guards the state behind R10's log lines
	failing     bool
	lastFailure time.Time
}

type page struct {
	Version string `json:"version"` // the city's version before the query ran
	Rows    []row  `json:"rows"`    // never null: a page without rows is broken (R9)
}

type row struct {
	hotel.Result
	SortKey string `json:"sortKey"` // Result hides it from the API's JSON
}

type quiet struct{}

func (quiet) Printf(context.Context, string, ...any) {}

// go-redis prints every failed dial to stderr; Cache logs changes of state
// instead (R10). The logger is global, so it is set once, before any client.
func init() { redis.SetLogger(quiet{}) }

// New returns a Cache in front of hotels, using the Redis at addr. It doesn't
// connect: Redis may be unreachable (R10).
func New(addr string, hotels Hotels, logger *slog.Logger) *Cache {
	return newCache(addr, hotels, logger, opTimeout)
}

func newCache(addr string, hotels Hotels, logger *slog.Logger, opTimeout time.Duration) *Cache {
	return &Cache{
		Hotels:    hotels,
		logger:    logger,
		opTimeout: opTimeout,
		quietTime: quietTime,
		rdb: redis.NewClient(&redis.Options{
			Addr:        addr,
			DialTimeout: opTimeout, ReadTimeout: opTimeout, WriteTimeout: opTimeout,
			ContextTimeoutEnabled:    true, // without it, a stalled Redis costs 5 s a call
			MaxRetries:               -1,   // none: Postgres is the retry
			DialerRetries:            1,
			MaintNotificationsConfig: &maintnotifications.Config{Mode: maintnotifications.ModeDisabled},
		}),
	}
}

// Trace makes a span of each Redis call that belongs to a trace. The span has the
// command's name only: a whole command would hold the page it stores (spec 014
// R12). Call it before the first Search.
func (c *Cache) Trace(tp trace.TracerProvider) error {
	return redisotel.InstrumentTracing(c.rdb, redisotel.WithTracerProvider(tp),
		redisotel.WithDBStatement(false), redisotel.WithCallerEnabled(false))
}

// Close closes the connections to Redis.
func (c *Cache) Close() error { return c.rdb.Close() }

// Search returns what the wrapped Hotels would. Concurrent callers may share
// the returned slice, so they must not modify it.
func (c *Cache) Search(ctx context.Context, p hotel.SearchParams) ([]hotel.Result, error) {
	city, ok := cacheableCity(p.City)
	if !ok {
		c.looked(telemetry.LookupBypass)
		return c.Hotels.Search(ctx, p)
	}
	key := pageKey(city, p)

	// The version is read before any query. Read after it, a page with old
	// rooms could be stored under the new version (R5).
	version, cached, err := c.read(ctx, city, key)
	if err != nil {
		c.looked(telemetry.LookupError)
		return c.Hotels.Search(ctx, p) // no version, so nothing may be stored
	}
	if rows, ok := decodePage(cached, version); ok {
		c.looked(telemetry.LookupHit)
		return rows, nil
	}
	c.looked(telemetry.LookupMiss)

	// One query per version and page (R7). The version is in the key so that a
	// search never joins a query that started before the version changed (R5).
	rows, err, _ := c.flight.Do(version+"|"+key, func() (any, error) {
		// Detached: the others still need the answer when the client that
		// started the query leaves.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), queryTimeout)
		defer cancel()
		// A caller that missed above can get here just after another flight
		// stored the page.
		if rows, ok := decodePage(c.readPage(ctx, key), version); ok {
			return rows, nil
		}
		rows, err := c.Hotels.Search(ctx, p)
		if err != nil {
			return nil, err
		}
		c.store(ctx, key, version, rows)
		return rows, nil
	})
	if err != nil {
		return nil, err
	}
	return rows.([]hotel.Result), nil
}

func (c *Cache) looked(result string) {
	if c.OnLookup != nil {
		c.OnLookup(result)
	}
}

// SearchChanged gives each city a new version, so no page stored before now is
// served again (R4). Call it once the transaction that changed the city's free
// rooms has ended. It works even when ctx is already cancelled. If Redis fails,
// the pages' TTL limits how long search stays wrong (R8).
func (c *Cache) SearchChanged(ctx context.Context, cities []string) {
	versions := map[string]string{}
	for _, name := range cities {
		if city, ok := cacheableCity(name); ok {
			versions[cityPrefix+city] = rand.Text() // not a counter: one that expired could repeat a version
		}
	}
	if len(versions) == 0 {
		return
	}
	_ = c.call(context.WithoutCancel(ctx), func(ctx context.Context) error {
		_, err := c.rdb.Pipelined(ctx, func(pipe redis.Pipeliner) error {
			for key, version := range versions {
				pipe.Set(ctx, key, version, versionTTL)
			}
			return nil
		})
		return err
	})
}

// read fetches the city's version and the page in one round trip. A missing
// version is "", a missing page is "".
func (c *Cache) read(ctx context.Context, city, key string) (version, cached string, err error) {
	err = c.call(ctx, func(ctx context.Context) error {
		values, err := c.rdb.MGet(ctx, cityPrefix+city, key).Result()
		if err != nil {
			return err
		}
		version, _ = values[0].(string)
		cached, _ = values[1].(string)
		return nil
	})
	return version, cached, err
}

// readPage fetches the page alone; "" when it is missing or Redis fails.
func (c *Cache) readPage(ctx context.Context, key string) (cached string) {
	_ = c.call(ctx, func(ctx context.Context) error {
		var err error
		cached, err = c.rdb.Get(ctx, key).Result()
		if errors.Is(err, redis.Nil) {
			return nil
		}
		return err
	})
	return cached
}

func (c *Cache) store(ctx context.Context, key, version string, results []hotel.Result) {
	rows := make([]row, len(results)) // never nil, so no rows is [] and not null
	for i, r := range results {
		rows[i] = row{Result: r, SortKey: r.SortKey}
	}
	b, err := json.Marshal(page{Version: version, Rows: rows})
	if err != nil {
		c.logger.ErrorContext(ctx, "search cache: encode page", "err", err)
		return
	}
	_ = c.call(ctx, func(ctx context.Context) error {
		return c.rdb.Set(ctx, key, b, pageTTL).Err()
	})
}

// call runs one Redis call with its time limit.
func (c *Cache) call(ctx context.Context, do func(context.Context) error) error {
	opCtx, cancel := context.WithTimeout(ctx, c.opTimeout)
	defer cancel()
	err := do(opCtx)
	if err == nil || ctx.Err() == nil { // else the client left, which says nothing about Redis
		c.note(ctx, err)
	}
	return err
}

// note logs when Redis calls start failing and when they work again (R10).
// One success isn't enough for "again": when only some calls fail, such as
// every write to a full Redis, each search has both kinds, and would log both
// lines. With more than quietTime between searches, such a Redis still logs
// both each time: at most one pair per quietTime.
func (c *Cache) note(ctx context.Context, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case err != nil:
		c.lastFailure = time.Now()
		if !c.failing {
			c.failing = true
			c.logger.WarnContext(ctx, "search cache failing, searching Postgres instead", "err", err)
		}
	case c.failing && time.Since(c.lastFailure) >= c.quietTime:
		c.failing = false
		c.logger.InfoContext(ctx, "search cache works again")
	}
}

// decodePage returns the rows of a stored page, or false when it is missing,
// broken (R9) or was read under another version (R5).
func decodePage(cached, version string) ([]hotel.Result, bool) {
	var pg page
	if json.Unmarshal([]byte(cached), &pg) != nil || pg.Rows == nil || pg.Version != version {
		return nil, false
	}
	results := make([]hotel.Result, len(pg.Rows))
	for i, r := range pg.Rows {
		results[i] = r.Result
		results[i].SortKey = r.SortKey
	}
	return results, true
}

// cacheableCity lowercases the ASCII letters of a trimmed city. It returns
// false for a city that is too long or not ASCII: Go and Postgres can disagree
// about lowercasing those, so one search could store another city's page (6.1).
func cacheableCity(city string) (string, bool) {
	if len(city) > maxCityBytes {
		return "", false
	}
	b := []byte(city)
	for i, ch := range b {
		if ch >= 0x80 {
			return "", false
		}
		if 'A' <= ch && ch <= 'Z' {
			b[i] = ch + 'a' - 'A'
		}
	}
	return string(b), true
}

// pageKey is equal for two searches exactly when they want the same page (R2).
// It hashes a JSON array, so no value can run into the next one.
func pageKey(city string, p hotel.SearchParams) string {
	b, _ := json.Marshal([]any{ // cannot fail: only strings, numbers and nil
		city, p.CheckIn.Format(time.DateOnly), p.CheckOut.Format(time.DateOnly), p.Guests,
		p.MinPrice, p.MaxPrice, p.Stars, p.MinRating, string(p.Sort), p.Limit, p.After,
	})
	sum := sha256.Sum256(b)
	return pagePrefix + hex.EncodeToString(sum[:])
}
