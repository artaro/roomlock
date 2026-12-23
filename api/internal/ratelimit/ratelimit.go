// Package ratelimit counts requests per client in memory (spec 021): each key
// has a token bucket. One process only; more replicas would need a shared store.
package ratelimit

import (
	"sync"
	"time"

	"golang.org/x/time/rate"
)

const (
	forgetAfter = 5 * time.Minute // how long a bucket stays full before its key goes (R10)
	sweepEvery  = time.Minute     // a sweep walks every key, so not on every call
)

// Limiter gives every key its own bucket of the same size and refill rate.
type Limiter struct {
	refill rate.Limit
	burst  int

	mu        sync.Mutex
	buckets   map[string]*rate.Limiter
	lastSweep time.Time
}

// New returns a limiter whose buckets start full with burst tokens and get
// one token back every interval.
func New(interval time.Duration, burst int) *Limiter {
	return &Limiter{refill: rate.Every(interval), burst: burst, buckets: map[string]*rate.Limiter{}}
}

// Allow takes one token from key's bucket at now. When the bucket is empty it
// returns false and how long until the next token.
func (l *Limiter) Allow(key string, now time.Time) (ok bool, retryAfter time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.sweep(now)
	b := l.buckets[key]
	if b == nil {
		b = rate.NewLimiter(l.refill, l.burst)
		l.buckets[key] = b
	}
	r := b.ReserveN(now, 1)
	if wait := r.DelayFrom(now); wait > 0 {
		r.CancelAt(now) // a refused request takes nothing
		return false, wait
	}
	return true, 0
}

// sweep forgets keys whose bucket has been full for forgetAfter. A new bucket
// starts full too, so forgetting one changes no answer.
func (l *Limiter) sweep(now time.Time) {
	if now.Sub(l.lastSweep) < sweepEvery {
		return
	}
	l.lastSweep = now
	for key, b := range l.buckets {
		if b.TokensAt(now.Add(-forgetAfter)) >= float64(l.burst) {
			delete(l.buckets, key)
		}
	}
}
