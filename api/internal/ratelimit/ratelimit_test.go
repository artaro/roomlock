package ratelimit

import (
	"testing"
	"time"
)

// Spec 021 R10: a key goes once its bucket has been full for 5 minutes, on the
// next call for any key that comes at least a minute after the last sweep.
func TestAuthLimit_R10_ForgetsRefilledKeys(t *testing.T) {
	start := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name  string
		uses  int             // tokens taken from "old" at start, one back each minute
		calls []time.Duration // for "other", after start; "old" goes on the last one
	}{
		{"full for 5 minutes", 3, []time.Duration{7*time.Minute + 50*time.Second, 9 * time.Minute}},
		// Due at 6:00, but the sweep at 5:30 puts the next one at 6:30.
		{"one sweep a minute", 1, []time.Duration{5*time.Minute + 30*time.Second, 6*time.Minute + 29*time.Second, 6*time.Minute + 30*time.Second}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := New(time.Minute, 10)
			for range tc.uses {
				l.Allow("old", start)
			}
			for i, after := range tc.calls {
				l.Allow("other", start.Add(after))
				_, held := l.buckets["old"]
				if want := i < len(tc.calls)-1; held != want {
					t.Fatalf("after the call at +%s: held = %v, want %v", after, held, want)
				}
			}
		})
	}
}
