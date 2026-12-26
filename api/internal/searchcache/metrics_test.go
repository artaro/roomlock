package searchcache

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/artaro/roomlock/api/internal/telemetry"
	"github.com/artaro/roomlock/api/internal/telemetry/telemetrytest"
)

// Spec 014 R4: each search counts once, by its first Redis read.
func TestMetrics_R4_CacheLookups(t *testing.T) {
	addr := redisAddr(t)
	reg := prometheus.NewRegistry()
	count := telemetry.CacheLookups(reg)
	want := telemetrytest.Samples{
		`roomlock_search_cache_lookups_total{result="hit"}`:    0,
		`roomlock_search_cache_lookups_total{result="miss"}`:   0,
		`roomlock_search_cache_lookups_total{result="error"}`:  0,
		`roomlock_search_cache_lookups_total{result="bypass"}`: 0,
	}
	check := func(step, moved string) {
		t.Helper()
		if moved != "" {
			want[`roomlock_search_cache_lookups_total{result="`+moved+`"}`]++
		}
		t.Log(step)
		telemetrytest.Scrape(t, reg).Want(t, want)
	}
	check("before any search", "")

	working, _ := testCache(t, addr, &fakeHotels{search: alwaysOneHotel}, slow)
	working.OnLookup = count
	p := search(randomCity())
	mustSearch(t, working, p)
	check("first search", "miss")
	mustSearch(t, working, p)
	check("same search", "hit")
	if err := working.rdb.Set(context.Background(), keyOf(t, p), "{", time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	mustSearch(t, working, p)
	check("broken page", "miss")
	mustSearch(t, working, search(strings.Repeat("x", maxCityBytes+1)))
	check("city too long", "bypass")

	down, _ := testCache(t, closedPort(t), &fakeHotels{search: alwaysOneHotel}, slow)
	down.OnLookup = count
	mustSearch(t, down, p)
	check("Redis down", "error")
}
