package ratelimit

import (
	"testing"
	"time"
)

// Spec 021 R10: a key goes once its bucket has been full for 5 minutes, on the
// next call for any key, and not before.
func TestAuthLimit_R10_ForgetsRefilledKeys(t *testing.T) {
	start := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	l := New(time.Minute, 10)
	for range 3 {
		l.Allow("old", start) // full again at +3 min, forgotten from +8 min
	}
	held := func() bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		_, ok := l.buckets["old"]
		return ok
	}
	l.Allow("other", start.Add(7*time.Minute+50*time.Second))
	if !held() {
		t.Fatal("the key was forgotten before its bucket had been full for 5 minutes")
	}
	l.Allow("other", start.Add(9*time.Minute))
	if held() {
		t.Fatal("the key is still held after its bucket had been full for 5 minutes")
	}
}
