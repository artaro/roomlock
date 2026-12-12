package hold

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// failsIn runs sql in a savepoint and returns Postgres's error code, or ""
// if the statement succeeded.
func failsIn(t *testing.T, tx pgx.Tx, sql string, args ...any) string {
	t.Helper()
	ctx := context.Background()
	sp, err := tx.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, err = sp.Exec(ctx, sql, args...)
	_ = sp.Rollback(ctx)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code
	}
	if err != nil {
		t.Fatalf("unexpected non-Postgres error: %v", err)
	}
	return ""
}

// Spec 009 R1: the holds table's checks, unique key and foreign keys.
func TestMigration_R1_HoldsSchemaConstraints(t *testing.T) {
	tx := testTx(t)
	ctx := context.Background()
	var userID, hotelID, roomTypeID int64
	if err := tx.QueryRow(ctx, `INSERT INTO users (email, password_hash) VALUES ('r1-holds@holds.test', 'x') RETURNING id`).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRow(ctx, `INSERT INTO hotels (name, city, stars) VALUES ('R1', 'TestCity-R1', 3) RETURNING id`).Scan(&hotelID); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRow(ctx, `INSERT INTO room_types (hotel_id, name, capacity, base_price) VALUES ($1, 'R1', 2, 100) RETURNING id`, hotelID).Scan(&roomTypeID); err != nil {
		t.Fatal(err)
	}

	const ins = `INSERT INTO holds (user_id, room_type_id, check_in, check_out, guests, total_price, status, idempotency_key, created_at, expires_at)
	             VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`
	in, out := day(0), day(3)
	created := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	expires := created.Add(HoldTTL)
	good := func() []any {
		return []any{userID, roomTypeID, in, out, 2, "300.00", "active", "k-ok", created, expires}
	}
	with := func(i int, v any) []any { a := good(); a[i] = v; return a }

	const check, unique, fk = "23514", "23505", "23503"
	for _, tc := range []struct {
		name string
		args []any
		want string
	}{
		{"guests 0", with(4, 0), check},
		{"guests 11", with(4, 11), check},
		{"negative price", with(5, "-0.01"), check},
		{"unknown status", with(6, "confirmed"), check},
		{"empty key", with(7, ""), check},
		{"129-byte key", with(7, strings.Repeat("k", 129)), check},
		{"check_out == check_in", with(3, in), check},
		{"31 nights", with(3, in.AddDate(0, 0, 31)), check},
		{"expires_at == created_at", with(9, created), check},
		{"unknown user", with(0, int64(-1)), fk},
		{"unknown room type", with(1, int64(-1)), fk},
	} {
		if got := failsIn(t, tx, ins, tc.args...); got != tc.want {
			t.Errorf("%s: code %q, want %q", tc.name, got, tc.want)
		}
	}
	if got := failsIn(t, tx, ins, with(3, in.AddDate(0, 0, 30))...); got != "" {
		t.Errorf("30 nights rejected with %s", got)
	}
	if _, err := tx.Exec(ctx, ins, good()...); err != nil {
		t.Fatalf("valid hold rejected: %v", err)
	}
	if got := failsIn(t, tx, ins, good()...); got != unique {
		t.Errorf("same (user_id, idempotency_key): code %q, want %q", got, unique)
	}
	if got := failsIn(t, tx, ins, with(7, "K-OK")...); got != "" {
		t.Errorf("keys should be case-sensitive, got %s", got)
	}
	if got := failsIn(t, tx, `DELETE FROM users WHERE id = $1`, userID); got != fk {
		t.Errorf("deleting a user with holds: code %q, want %q (ON DELETE RESTRICT)", got, fk)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM room_types WHERE id = $1`, roomTypeID); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM holds WHERE user_id = $1`, userID).Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != 0 {
		t.Errorf("%d holds left after deleting their room type, want 0 (ON DELETE CASCADE)", left)
	}
	var indexDef string
	if err := tx.QueryRow(ctx, `SELECT indexdef FROM pg_indexes WHERE indexname = 'holds_active_expires_at_idx'`).Scan(&indexDef); err != nil {
		t.Fatalf("partial index missing: %v", err)
	}
	if want := "(expires_at, id) WHERE (status = 'active'::text)"; !strings.Contains(indexDef, want) {
		t.Errorf("index = %s, want it to contain %s", indexDef, want)
	}
}

// Spec 009 R3: a hold locks one room on every night and snapshots the price.
func TestRepoCreateHold_R3_LocksInventoryAndSnapshotsPrice(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	// Weekday and weekend rates: the total must be the exact sum.
	rt := f.roomType(2, 5, day(0), day(5), func(d time.Time) string {
		if d.Weekday() == time.Saturday || d.Weekday() == time.Sunday {
			return "1499.99"
		}
		return "1000.50"
	})
	user := f.users(1)[0]
	now := time.Date(2027, 1, 10, 9, 30, 15, 987654321, time.FixedZone("ICT", 7*3600))

	res, err := f.repo.CreateHold(ctx, f.input(user, rt, day(0), day(3), 2, "r3"), now)
	if err != nil {
		t.Fatal(err)
	}
	var want string
	f.must(f.pool.QueryRow(ctx, `SELECT SUM(price)::text FROM inventory WHERE room_type_id = $1 AND night >= $2 AND night < $3`, rt, day(0), day(3)).Scan(&want))
	h := res.Hold
	wantCreated := now.UTC().Truncate(time.Second)
	switch {
	case !res.Created:
		t.Error("Created = false, want true")
	case h.ID <= 0 || h.HotelID != f.hotel || h.RoomTypeID != rt || h.Nights != 3 || h.Guests != 2:
		t.Errorf("hold = %+v", h)
	case !h.CheckIn.Equal(day(0)) || !h.CheckOut.Equal(day(3)):
		t.Errorf("stay = %v..%v", h.CheckIn, h.CheckOut)
	case h.TotalPrice != want:
		t.Errorf("TotalPrice = %s, want %s", h.TotalPrice, want)
	case h.Status != StatusActive:
		t.Errorf("Status = %s", h.Status)
	case !h.CreatedAt.Equal(wantCreated) || h.CreatedAt.Location() != time.UTC:
		t.Errorf("CreatedAt = %v, want %v in UTC", h.CreatedAt, wantCreated)
	case !h.ExpiresAt.Equal(wantCreated.Add(10*time.Minute)) || h.ExpiresAt.Location() != time.UTC:
		t.Errorf("ExpiresAt = %v, want CreatedAt + 10m in UTC", h.ExpiresAt)
	}
	if got := f.held(rt, day(0), day(5)); !slices.Equal(got, []int{1, 1, 1, 0, 0}) {
		t.Errorf("held = %v, want [1 1 1 0 0]", got)
	}
	got, err := f.repo.GetHold(ctx, h.ID, user, now)
	if err != nil || got != h {
		t.Errorf("GetHold = %+v, %v; want %+v", got, err, h)
	}
}

// Spec 009 R4: unknown room type, too many guests, and no room on a night
// all roll back without touching inventory or recording the key.
func TestRepoCreateHold_R4_NotFoundCapacityAndAvailabilityErrors(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	rt := f.roomType(2, 5, day(0), day(3), price("100.00"))
	gap := f.roomType(2, 5, day(0), day(2), price("100.00")) // no row for night 3
	user := f.users(1)[0]
	now := time.Now()

	var missing int64
	f.must(f.pool.QueryRow(ctx, `SELECT COALESCE(MAX(id), 0) + 1000000 FROM room_types`).Scan(&missing))
	f.setInventory(rt, day(1), 5, 3, 2) // night 2 sold out; nights 1 and 3 have rooms

	for _, tc := range []struct {
		name string
		in   CreateInput
		want error
	}{
		{"unknown room type", f.input(user, missing, day(0), day(3), 2, "k"), ErrNotFound},
		{"guests over capacity", f.input(user, rt, day(0), day(3), 3, "k"), ErrCapacityExceeded},
		{"bottleneck night full", f.input(user, rt, day(0), day(3), 2, "k"), ErrNoAvailability},
		{"missing night row", f.input(user, gap, day(0), day(3), 2, "k"), ErrNoAvailability},
	} {
		if _, err := f.repo.CreateHold(ctx, tc.in, now); !errors.Is(err, tc.want) {
			t.Errorf("%s: err = %v, want %v", tc.name, err, tc.want)
		}
	}
	if got := f.held(rt, day(0), day(3)); !slices.Equal(got, []int{0, 3, 0}) {
		t.Errorf("held = %v, want [0 3 0] (unchanged)", got)
	}
	if got := f.held(gap, day(0), day(2)); !slices.Equal(got, []int{0, 0}) {
		t.Errorf("gap held = %v, want [0 0]", got)
	}
	if n := f.count(`SELECT count(*) FROM holds WHERE user_id = $1`, user); n != 0 {
		t.Errorf("%d holds recorded, want 0", n)
	}
	// The key was not recorded, so it works once the request is fixed.
	if res, err := f.repo.CreateHold(ctx, f.input(user, rt, day(2), day(3), 2, "k"), now); err != nil || !res.Created {
		t.Errorf("retry with the same key: %+v, %v; want a new hold", res, err)
	}
}

// Spec 009 R5: replays, conflicts, failed calls and per-user key scope.
func TestRepoCreateHold_R5_IdempotencyReplayConflictAndUserScoping(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	rt := f.roomType(4, 1, day(0), day(5), price("250.00"))
	other := f.roomType(4, 5, day(0), day(5), price("250.00"))
	u := f.users(2)
	a, b := u[0], u[1]
	now := time.Now().UTC()

	first, err := f.repo.CreateHold(ctx, f.input(a, rt, day(0), day(2), 2, "hold-1"), now)
	if err != nil || !first.Created {
		t.Fatalf("first: %+v, %v", first, err)
	}

	// Replay with 0 rooms left: same hold, nothing changes.
	replay, err := f.repo.CreateHold(ctx, f.input(a, rt, day(0), day(2), 2, "hold-1"), now.Add(time.Minute))
	if err != nil || replay.Created || replay.Hold != first.Hold {
		t.Errorf("replay = %+v, %v; want Created=false and %+v", replay, err, first.Hold)
	}
	if got := f.held(rt, day(0), day(2)); !slices.Equal(got, []int{1, 1}) {
		t.Errorf("held after replay = %v, want [1 1]", got)
	}

	// Any differing parameter is a conflict and changes nothing.
	for _, in := range []CreateInput{
		f.input(a, other, day(0), day(2), 2, "hold-1"),
		f.input(a, rt, day(1), day(2), 2, "hold-1"),
		f.input(a, rt, day(0), day(3), 2, "hold-1"),
		f.input(a, rt, day(0), day(2), 1, "hold-1"),
	} {
		if _, err := f.repo.CreateHold(ctx, in, now); !errors.Is(err, ErrIdempotencyConflict) {
			t.Errorf("%+v: err = %v, want ErrIdempotencyConflict", in, err)
		}
	}

	// Keys are case-sensitive: "HOLD-1" is a fresh attempt (and finds no room).
	if _, err := f.repo.CreateHold(ctx, f.input(a, rt, day(0), day(2), 2, "HOLD-1"), now); !errors.Is(err, ErrNoAvailability) {
		t.Errorf("HOLD-1: err = %v, want ErrNoAvailability", err)
	}
	// A failed call recorded nothing, so the key works later.
	if res, err := f.repo.CreateHold(ctx, f.input(a, other, day(0), day(2), 2, "HOLD-1"), now); err != nil || !res.Created {
		t.Errorf("HOLD-1 retried on another room: %+v, %v", res, err)
	}

	// Another user's identical key does not collide.
	resB, err := f.repo.CreateHold(ctx, f.input(b, other, day(0), day(2), 2, "hold-1"), now)
	if err != nil || !resB.Created || resB.Hold.ID == first.Hold.ID {
		t.Errorf("user B with the same key: %+v, %v; want a new hold", resB, err)
	}

	// Replay after expiry reports "expired" and still never re-holds.
	late, err := f.repo.CreateHold(ctx, f.input(a, rt, day(0), day(2), 2, "hold-1"), first.Hold.ExpiresAt)
	if err != nil || late.Created || late.Hold.Status != StatusExpired || late.Hold.ID != first.Hold.ID {
		t.Errorf("replay at expires_at = %+v, %v; want the same hold, expired", late, err)
	}

	// Replay at the 5-hold cap still succeeds.
	for i := 0; i < 3; i++ {
		if _, err := f.repo.CreateHold(ctx, f.input(a, other, day(2), day(3), 1, fmt.Sprintf("fill-%d", i)), now); err != nil {
			t.Fatal(err)
		}
	}
	if n := f.count(`SELECT count(*) FROM holds WHERE user_id = $1 AND status = 'active'`, a); n != 5 {
		t.Fatalf("user A has %d active holds, want 5", n)
	}
	if res, err := f.repo.CreateHold(ctx, f.input(a, rt, day(0), day(2), 2, "hold-1"), now); err != nil || res.Created {
		t.Errorf("replay at the cap = %+v, %v; want Created=false", res, err)
	}
}

// isDeadlock reports a Postgres deadlock (SQLSTATE 40P01).
func isDeadlock(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "40P01"
}

// tally counts successes and expected errors, and reports every other error.
func tally(t *testing.T, errs []error, expected error) (ok, want int) {
	t.Helper()
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, expected):
			want++
		case isDeadlock(err):
			t.Errorf("deadlock: %v", err)
		default:
			t.Errorf("unexpected error: %v", err)
		}
	}
	return ok, want
}

// Spec 009 R6: 100 users race for the last room(s); no oversell.
func TestRepoCreateHold_R6_NoOversellUnderConcurrency(t *testing.T) {
	for _, free := range []int{1, 3} {
		t.Run(fmt.Sprintf("%d free", free), func(t *testing.T) {
			f := newFixture(t)
			ctx := context.Background()
			rt := f.roomType(2, 10, day(0), day(3), price("100.00"))
			f.setInventory(rt, day(1), 10, 0, 10-free) // the bottleneck night
			users := f.users(100)

			errs := concurrently(100, func(i int) error {
				_, err := f.repo.CreateHold(ctx, f.input(users[i], rt, day(0), day(3), 2, fmt.Sprintf("k-%d", i)), time.Now())
				return err
			})
			ok, none := tally(t, errs, ErrNoAvailability)
			if ok != free || none != 100-free {
				t.Errorf("%d created, %d no_availability; want %d and %d", ok, none, free, 100-free)
			}
			if n := f.count(`SELECT count(*) FROM holds WHERE room_type_id = $1 AND status = 'active'`, rt); n != free {
				t.Errorf("%d active holds, want %d", n, free)
			}
			if got := f.held(rt, day(0), day(3)); !allEqual(got, free) {
				t.Errorf("held = %v, want %d on every night", got, free)
			}
			if n := f.count(`SELECT count(*) FROM inventory WHERE room_type_id = $1 AND held + booked > total`, rt); n != 0 {
				t.Errorf("%d oversold nights", n)
			}
		})
	}
}

// Spec 009 R7: overlapping multi-night stays lock in one order; no deadlock.
func TestRepoCreateHold_R7_OverlappingStaysNoDeadlock(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	rt := f.roomType(2, 100, day(0), day(5), price("100.00"))
	users := f.users(40)
	stays := [][2]int{{0, 3}, {1, 4}, {2, 5}, {0, 5}}

	errs := concurrently(40, func(i int) error {
		s := stays[i%len(stays)]
		_, err := f.repo.CreateHold(ctx, f.input(users[i], rt, day(s[0]), day(s[1]), 1, "k"), time.Now())
		return err
	})
	if ok, _ := tally(t, errs, nil); ok != 40 {
		t.Errorf("%d created, want 40", ok)
	}
	want := make([]int, 5)
	for i := 0; i < 40; i++ {
		s := stays[i%len(stays)]
		for n := s[0]; n < s[1]; n++ {
			want[n]++
		}
	}
	if got := f.held(rt, day(0), day(5)); !slices.Equal(got, want) {
		t.Errorf("held = %v, want %v", got, want)
	}
}

// Spec 009 R8: 50 identical retries on the last room all get the one hold.
func TestRepoCreateHold_R8_ConcurrentIdempotentReplayOnLastRoom(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	rt := f.roomType(2, 1, day(0), day(3), price("100.00"))
	user := f.users(1)[0]

	results := make([]CreateResult, 50)
	errs := concurrently(50, func(i int) error {
		var err error
		results[i], err = f.repo.CreateHold(ctx, f.input(user, rt, day(0), day(3), 2, "same-key"), time.Now())
		return err
	})
	tally(t, errs, nil)
	created := 0
	for _, r := range results {
		if r.Created {
			created++
		}
		h, f0 := r.Hold, results[0].Hold
		if h.ID != f0.ID || h.TotalPrice != f0.TotalPrice || !h.CreatedAt.Equal(f0.CreatedAt) || !h.ExpiresAt.Equal(f0.ExpiresAt) {
			t.Errorf("hold %+v differs from %+v", h, f0)
		}
	}
	if created != 1 {
		t.Errorf("%d created, want 1 (and 49 replays)", created)
	}
	if n := f.count(`SELECT count(*) FROM holds WHERE user_id = $1`, user); n != 1 {
		t.Errorf("%d holds, want 1", n)
	}
	if got := f.held(rt, day(0), day(3)); !allEqual(got, 1) {
		t.Errorf("held = %v, want 1 on every night", got)
	}
}

// Spec 009 R9: only the owner sees a hold; expiry is reported at read time.
func TestRepoGetHold_R9_OwnerOnlyAndEffectiveExpiry(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	rt := f.roomType(2, 5, day(0), day(3), price("100.00"))
	u := f.users(2)
	f.must(f.pool.QueryRow(ctx, `UPDATE users SET role = 'admin' WHERE id = $1 RETURNING id`, u[1]).Scan(new(int64)))
	now := time.Now()
	res, err := f.repo.CreateHold(ctx, f.input(u[0], rt, day(0), day(3), 2, "k"), now)
	if err != nil {
		t.Fatal(err)
	}
	h := res.Hold

	if got, err := f.repo.GetHold(ctx, h.ID, u[0], now); err != nil || got != h {
		t.Errorf("owner: %+v, %v", got, err)
	}
	if _, err := f.repo.GetHold(ctx, h.ID, u[1], now); !errors.Is(err, ErrNotFound) {
		t.Errorf("another user (an admin): err = %v, want ErrNotFound", err)
	}
	if _, err := f.repo.GetHold(ctx, h.ID+1_000_000, u[0], now); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown id: err = %v, want ErrNotFound", err)
	}
	got, err := f.repo.GetHold(ctx, h.ID, u[0], h.ExpiresAt)
	if err != nil || got.Status != StatusExpired {
		t.Errorf("at expires_at: %+v, %v; want status expired", got, err)
	}
	if n := f.count(`SELECT count(*) FROM holds WHERE id = $1 AND status = 'active'`, h.ID); n != 1 {
		t.Error("GetHold changed the row; it must only report expiry")
	}
	if got := f.held(rt, day(0), day(3)); !allEqual(got, 1) {
		t.Errorf("held = %v, want 1 (GetHold releases nothing)", got)
	}
}

// insertExpired adds a hold that expired at the pinned clock and takes its
// room on every night, as CreateHold would have.
func (f *fixture) insertExpired(user, roomType int64, from, to time.Time, key string, expiresAt time.Time) {
	f.t.Helper()
	ctx := context.Background()
	_, err := f.pool.Exec(ctx, `
		INSERT INTO holds (user_id, room_type_id, check_in, check_out, guests, total_price, idempotency_key, created_at, expires_at)
		VALUES ($1, $2, $3, $4, 1, 0, $5, $6, $7)`,
		user, roomType, from, to, key, expiresAt.Add(-HoldTTL), expiresAt)
	f.must(err)
	_, err = f.pool.Exec(ctx, `UPDATE inventory SET held = held + 1 WHERE room_type_id = $1 AND night >= $2 AND night < $3`, roomType, from, to)
	f.must(err)
}

// Spec 009 R10: the sweeper's boundary, multi-worker safety, and no deadlock
// against CreateHold; RunExpiry runs at start and stops on cancel.
func TestExpireHolds_R10_MultiWorkerAndConcurrentCreateHold(t *testing.T) {
	ctx := context.Background()
	lockExpiry(t)

	t.Run("boundary", func(t *testing.T) {
		f := newFixture(t)
		rt := f.roomType(2, 5, day(0), day(3), price("100.00"))
		u := f.users(2)
		f.insertExpired(u[0], rt, day(0), day(3), "at", pinned)                     // expires_at == now: expired
		f.insertExpired(u[1], rt, day(0), day(3), "after", pinned.Add(time.Second)) // still active
		n, err := f.repo.ExpireHolds(ctx, pinned, 10)
		if err != nil || n != 1 {
			t.Fatalf("ExpireHolds = %d, %v; want 1", n, err)
		}
		if f.count(`SELECT count(*) FROM holds WHERE user_id = $1 AND status = 'expired'`, u[0]) != 1 ||
			f.count(`SELECT count(*) FROM holds WHERE user_id = $1 AND status = 'active'`, u[1]) != 1 {
			t.Error("wrong hold expired")
		}
		if got := f.held(rt, day(0), day(3)); !allEqual(got, 1) {
			t.Errorf("held = %v, want 1 on every night", got)
		}
	})

	t.Run("five workers", func(t *testing.T) {
		f := newFixture(t)
		rts := []int64{
			f.roomType(2, 30, day(0), day(5), price("100.00")),
			f.roomType(2, 30, day(0), day(5), price("100.00")),
			f.roomType(2, 30, day(0), day(5), price("100.00")),
		}
		users := f.users(25)
		for i, u := range users {
			s := i % 3
			f.insertExpired(u, rts[i%len(rts)], day(s), day(s+2), "k", pinned.Add(-time.Duration(i)*time.Second))
		}
		counts := make([]int, 5)
		errs := concurrently(5, func(w int) error {
			for {
				n, err := f.repo.ExpireHolds(ctx, pinned, 10)
				counts[w] += n
				if err != nil || n == 0 {
					return err
				}
			}
		})
		tally(t, errs, nil)
		sum := 0
		for _, c := range counts {
			sum += c
		}
		if sum != 25 {
			t.Errorf("workers expired %d holds in total, want exactly 25 (%v)", sum, counts)
		}
		for _, rt := range rts {
			if got := f.held(rt, day(0), day(5)); !allEqual(got, 0) {
				t.Errorf("room type %d held = %v, want 0", rt, got)
			}
		}
	})

	t.Run("with CreateHold", func(t *testing.T) {
		f := newFixture(t)
		rts := []int64{
			f.roomType(2, 100, day(0), day(5), price("100.00")),
			f.roomType(2, 100, day(0), day(5), price("100.00")),
		}
		expiring := f.users(30)
		for i, u := range expiring {
			s := i % 3
			f.insertExpired(u, rts[i%2], day(s), day(s+3), "old", pinned.Add(-time.Second))
		}
		creators := f.users(30)
		errs := concurrently(36, func(i int) error {
			if i >= 30 {
				_, err := f.repo.ExpireHolds(ctx, pinned, 5)
				return err
			}
			s := (i + 1) % 3
			_, err := f.repo.CreateHold(ctx, f.input(creators[i], rts[i%2], day(s), day(s+2), 1, "new"), pinned)
			return err
		})
		tally(t, errs, nil)
		// Finish the sweep, then compare held with the remaining active holds.
		for {
			n, err := f.repo.ExpireHolds(ctx, pinned, 100)
			if err != nil {
				t.Fatal(err)
			}
			if n == 0 {
				break
			}
		}
		for _, rt := range rts {
			var want []int
			for d := 0; d < 5; d++ {
				want = append(want, f.count(`SELECT count(*)::int FROM holds WHERE room_type_id = $1 AND status = 'active' AND check_in <= $2 AND check_out > $2`, rt, day(d)))
			}
			if got := f.held(rt, day(0), day(5)); !slices.Equal(got, want) {
				t.Errorf("room type %d held = %v, want %v (active holds per night)", rt, got, want)
			}
		}
		if n := f.count(`SELECT count(*) FROM holds WHERE user_id = ANY($1) AND status = 'active'`, expiring); n != 0 {
			t.Errorf("%d old holds still active", n)
		}
	})
}

// Spec 009 R15: at most 5 active, unexpired holds per user, even in parallel.
func TestRepoCreateHold_R15_ActiveHoldCapPerUser(t *testing.T) {
	ctx := context.Background()

	t.Run("sequential", func(t *testing.T) {
		f := newFixture(t)
		rt := f.roomType(2, 20, day(0), day(3), price("100.00"))
		user := f.users(1)[0]
		now := time.Now().UTC()
		var first Hold
		for i := 0; i < 5; i++ {
			res, err := f.repo.CreateHold(ctx, f.input(user, rt, day(0), day(3), 1, fmt.Sprintf("k-%d", i)), now)
			if err != nil {
				t.Fatalf("hold %d: %v", i+1, err)
			}
			if i == 0 {
				first = res.Hold
			}
		}
		if _, err := f.repo.CreateHold(ctx, f.input(user, rt, day(0), day(3), 1, "k-6"), now); !errors.Is(err, ErrTooManyHolds) {
			t.Errorf("6th hold: err = %v, want ErrTooManyHolds", err)
		}
		if got := f.held(rt, day(0), day(3)); !allEqual(got, 5) {
			t.Errorf("held = %v, want 5 (6th changed nothing)", got)
		}
		if n := f.count(`SELECT count(*) FROM holds WHERE user_id = $1 AND idempotency_key = 'k-6'`, user); n != 0 {
			t.Error("the refused key was recorded")
		}
		if res, err := f.repo.CreateHold(ctx, f.input(user, rt, day(0), day(3), 1, "k-0"), now); err != nil || res.Created {
			t.Errorf("replay at the cap: %+v, %v; want Created=false", res, err)
		}
		// Once the first hold's time is up it stops counting, before any sweep.
		res, err := f.repo.CreateHold(ctx, f.input(user, rt, day(0), day(3), 1, "k-6"), first.ExpiresAt)
		if err != nil || !res.Created {
			t.Errorf("after one hold expired: %+v, %v; want a new hold", res, err)
		}
	})

	t.Run("20 in parallel", func(t *testing.T) {
		f := newFixture(t)
		rt := f.roomType(2, 20, day(0), day(3), price("100.00"))
		user := f.users(1)[0]
		errs := concurrently(20, func(i int) error {
			_, err := f.repo.CreateHold(ctx, f.input(user, rt, day(0), day(3), 1, fmt.Sprintf("k-%d", i)), time.Now())
			return err
		})
		ok, capped := tally(t, errs, ErrTooManyHolds)
		if ok != 5 || capped != 15 {
			t.Errorf("%d created, %d too_many_holds; want 5 and 15", ok, capped)
		}
		if n := f.count(`SELECT count(*) FROM holds WHERE user_id = $1 AND status = 'active'`, user); n != 5 {
			t.Errorf("%d active holds, want 5", n)
		}
	})
}
