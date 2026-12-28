package experiment

import (
	"encoding/binary"
	"fmt"
	"math"
	"math/rand/v2"
	"testing"
)

// Spec 015 R2: buckets computed with Python's hashlib. A visitor in bucket b
// is in the treatment from b+1 percent on.
func TestAssign_R2_KnownBuckets(t *testing.T) {
	for _, tc := range []struct {
		key, visitor string
		bucket       int
	}{
		{"price-display", "00000000-0000-4000-8000-000000000000", 89},
		{"photo-size", "00000000-0000-4000-8000-000000000000", 28},
		{"price-display", "7f3c1e52-9a4b-4d6e-8c21-5b0f9e7a1d34", 80},
		{"photo-size", "7f3c1e52-9a4b-4d6e-8c21-5b0f9e7a1d34", 5},
	} {
		if got := Assign(tc.key, tc.bucket, tc.visitor); got != Control {
			t.Errorf("%s, %s at %d%%: %s, want control", tc.key, tc.visitor, tc.bucket, got)
		}
		if got := Assign(tc.key, tc.bucket+1, tc.visitor); got != Treatment {
			t.Errorf("%s, %s at %d%%: %s, want treatment", tc.key, tc.visitor, tc.bucket+1, got)
		}
	}
}

func randomVisitor(r *rand.Rand) string {
	var b [16]byte
	binary.BigEndian.PutUint64(b[:8], r.Uint64())
	binary.BigEndian.PutUint64(b[8:], r.Uint64())
	b[6] = b[6]&0x0f | 0x40 // version 4
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// Spec 015 R2: the split is as asked, and one experiment's treatment is
// spread evenly over another experiment's variants.
func TestAssign_R2_SplitsEvenlyAndIndependently(t *testing.T) {
	const visitors = 1_000_000
	percents := []int{10, 50, 90}
	treated := make([]int, len(percents))
	both := 0
	r := rand.New(rand.NewPCG(15, 2))
	for range visitors {
		id := randomVisitor(r)
		for i, percent := range percents {
			if Assign("price-display", percent, id) != Treatment {
				continue
			}
			treated[i]++
			if percent == 50 && Assign("photo-size", 50, id) == Treatment {
				both++
			}
		}
	}
	for i, percent := range percents {
		if share := 100 * float64(treated[i]) / visitors; math.Abs(share-float64(percent)) > 0.2 {
			t.Errorf("treatment's share at %d%% = %.3f%%, want within 0.2 points", percent, share)
		}
	}
	if share := 100 * float64(both) / float64(treated[1]); math.Abs(share-50) > 0.3 {
		t.Errorf("of one treatment, %.3f%% are in the other experiment's, want 50%% within 0.3 points", share)
	}
}
