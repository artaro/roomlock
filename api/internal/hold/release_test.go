package hold

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

// Spec 010 R11: releasing a hold gives its room back once; a second release
// changes nothing; booked, expired and other users' holds are refused; and a
// released hold no longer counts toward the 5-hold cap (009 R15).
func TestRelease_R11_ReleasesAndIsIdempotent(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	rt := f.roomType(2, 10, day(0), day(3), price("100.00"))
	users := f.users(2)
	u, other := users[0], users[1]
	now := time.Now()
	create := func(key string, at time.Time) Hold {
		t.Helper()
		res, err := f.repo.CreateHold(ctx, f.input(u, rt, day(0), day(3), 2, key), at)
		f.must(err)
		return res.Hold
	}

	h := create("a", now)
	if _, err := f.repo.ReleaseHold(ctx, h.ID, other, now); !errors.Is(err, ErrNotFound) {
		t.Errorf("another user's release: %v", err)
	}
	if _, err := f.repo.ReleaseHold(ctx, 9223372036854775807, u, now); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown hold: %v", err)
	}
	if got := f.held(rt, day(0), day(3)); !allEqual(got, 1) {
		t.Fatalf("held before release: %v", got)
	}
	got, err := f.repo.ReleaseHold(ctx, h.ID, u, now)
	if err != nil || got.ID != h.ID || got.Status != StatusReleased || got.TotalPrice != h.TotalPrice {
		t.Fatalf("ReleaseHold = %+v, %v", got, err)
	}
	if held := f.held(rt, day(0), day(3)); !allEqual(held, 0) {
		t.Errorf("held after release: %v", held)
	}
	again, err := f.repo.ReleaseHold(ctx, h.ID, u, now.Add(time.Hour))
	if err != nil || again != got {
		t.Errorf("second release = %+v, %v; want %+v", again, err, got)
	}
	if held := f.held(rt, day(0), day(3)); !allEqual(held, 0) {
		t.Errorf("held after second release: %v", held)
	}

	// Ten concurrent releases of one hold give its room back once.
	h = create("b", now)
	errs := concurrently(10, func(int) error {
		_, err := f.repo.ReleaseHold(ctx, h.ID, u, now)
		return err
	})
	for i, err := range errs {
		if err != nil {
			t.Errorf("concurrent release %d: %v", i, err)
		}
	}
	if held := f.held(rt, day(0), day(3)); !allEqual(held, 0) {
		t.Errorf("held after concurrent releases: %v", held)
	}

	// Booked: refused, nothing moves. (The booking package moves the
	// inventory; here the status alone is enough.)
	booked := create("c", now)
	_, err = f.pool.Exec(ctx, `UPDATE holds SET status = 'booked' WHERE id = $1`, booked.ID)
	f.must(err)
	if _, err := f.repo.ReleaseHold(ctx, booked.ID, u, now); !errors.Is(err, ErrBooked) {
		t.Errorf("release of a booked hold: %v", err)
	}
	// Expired, swept or not: refused.
	old := create("d", now.Add(-HoldTTL))
	if _, err := f.repo.ReleaseHold(ctx, old.ID, u, now); !errors.Is(err, ErrNotActive) {
		t.Errorf("release at expires_at: %v", err)
	}
	_, err = f.pool.Exec(ctx, `UPDATE holds SET status = 'expired' WHERE id = $1`, old.ID)
	f.must(err)
	if _, err := f.repo.ReleaseHold(ctx, old.ID, u, now); !errors.Is(err, ErrNotActive) {
		t.Errorf("release of a swept hold: %v", err)
	}
	if held := f.held(rt, day(0), day(3)); !allEqual(held, 2) { // booked + old, untouched
		t.Errorf("held after refused releases: %v", held)
	}

	// The cap: five active holds fill it; releasing one frees a slot. The
	// hand-set rows above stop counting toward held, as a sweep and a
	// booking would make them.
	_, err = f.pool.Exec(ctx, `UPDATE inventory SET held = 0 WHERE room_type_id = $1`, rt)
	f.must(err)
	var active []Hold
	for i := 0; i < MaxActiveHoldsPerUser; i++ {
		active = append(active, create(fmt.Sprintf("cap-%d", i), now))
	}
	if _, err := f.repo.CreateHold(ctx, f.input(u, rt, day(0), day(3), 2, "cap-over"), now); !errors.Is(err, ErrTooManyHolds) {
		t.Fatalf("sixth hold: %v", err)
	}
	if _, err := f.repo.ReleaseHold(ctx, active[0].ID, u, now); err != nil {
		t.Fatal(err)
	}
	if _, err := f.repo.CreateHold(ctx, f.input(u, rt, day(0), day(3), 2, "cap-after"), now); err != nil {
		t.Errorf("hold after a release: %v", err)
	}
}
