package main

import (
	"context"
	"crypto/rand"
	"fmt"
	"log/slog"
	"reflect"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/artaro/roomlock/api/internal/experiment"
)

const day = 24 * time.Hour

// newVisitor returns a random visitor ID, a version 4 UUID.
func newVisitor() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b) // never fails
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// Spec 017 R24: /daily unlinks every ID first seen over 180 days ago, once, and no number
// in any experiment's results changes.
func TestDaily_R24_ResultsStay(t *testing.T) {
	conn, url := ownDatabase(t)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := conn.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	now := time.Date(2031, 1, 10, 20, 30, 0, 0, time.UTC)
	old := now.Add(-181 * day)

	// 30 experiments of 5 visitors a variant, where 10 come in the same second and every
	// other one books. So the sample depends on who of them came first.
	var keys []string
	expose := func(key, visitor, variant string, at time.Time) {
		t.Helper()
		exec(`INSERT INTO experiment_exposures (experiment_id, visitor_id, variant, exposed_at)
			SELECT id, $2, $3, $4 FROM experiments WHERE key = $1`, key, visitor, variant, at)
	}
	book := func(visitor string, at time.Time) {
		t.Helper()
		exec(`INSERT INTO visitor_bookings (event_id, visitor_id, occurred_at) VALUES (gen_random_uuid(), $1, $2)`, visitor, at)
	}
	for i := range 30 {
		key := fmt.Sprintf("price-display-%d", i+2)
		keys = append(keys, key)
		exec(`INSERT INTO experiments (key, description, treatment_percent, baseline_bps, minimum_effect_bps,
		                               planned_control, planned_treatment, started_at)
			VALUES ($1, 'd', 50, 1000, 200, 5, 5, $2)`, key, old.Add(-day))
		for j := range 20 {
			visitor := newVisitor()
			expose(key, visitor, []string{"control", "treatment"}[j/10], old)
			if j%2 == 0 {
				book(visitor, old.Add(time.Hour))
			}
		}
	}
	keys = append(keys, "sim-old")
	if err := pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
		_, err := experiment.Simulate(ctx, tx, experiment.Simulation{
			Key: "sim-old", BaselineBps: 4000, MinimumEffectBps: 2000, ControlBps: 4000, TreatmentBps: 6000, Seed: 1,
		}, now.Add(-170*day))
		return err
	}); err != nil {
		t.Fatal(err)
	}

	// Around the limit, in the first experiment and after its sample.
	key := keys[0]
	seen := map[string]string{}
	for name, at := range map[string]time.Time{
		"179 days": now.Add(-179 * day), "180 days": now.Add(-180 * day), "180 days and a second": now.Add(-180*day - time.Second),
		"181 days": old,
	} {
		seen[name] = newVisitor()
		expose(key, seen[name], "control", at)
	}
	// Seen again lately, in another experiment: the first time counts, for all of it.
	expose(keys[1], seen["181 days"], "control", now.Add(-day))
	book(seen["181 days"], now.Add(-day))
	seen["only booked"] = newVisitor()
	book(seen["only booked"], old)
	// Bookings: two of IDs above, and one that was never confirmed, so nothing else has its ID.
	seen["unconfirmed"], seen["unconfirmed lately"] = newVisitor(), newVisitor()
	exec(`INSERT INTO hotels (name, city, stars) VALUES ('H', 'C', 3)`)
	exec(`INSERT INTO room_types (hotel_id, name, capacity, base_price) SELECT id, 'R', 2, 100 FROM hotels`)
	exec(`INSERT INTO inventory (room_type_id, night, total, held, booked, price) SELECT id, $1::date, 9, 0, 0, 100 FROM room_types`, now)
	exec(`INSERT INTO users (email, password_hash) VALUES ('r24@example.com', 'x')`)
	for name, at := range map[string]time.Time{
		"181 days": now.Add(-day), "179 days": now.Add(-179 * day), "unconfirmed": old, "unconfirmed lately": now.Add(-179 * day),
	} {
		exec(`
			WITH h AS (INSERT INTO holds (user_id, room_type_id, check_in, check_out, guests, total_price, status, idempotency_key, created_at, expires_at)
			           SELECT u.id, rt.id, '2031-03-01', '2031-03-03', 2, 300, 'booked', $1, $3, $3::timestamptz + interval '10 minutes' FROM users u, room_types rt
			           RETURNING id, user_id)
			INSERT INTO bookings (user_id, hold_id, status, payment_method, total_price, free_cancellation, idempotency_key, charge_ref, created_at, confirmed_at, visitor_id)
			SELECT user_id, id, 'confirmed', 'pm_card_ok', 300, true, $1, 'ch_' || id, $3, $3, $2 FROM h`, name, seen[name], at)
	}

	results := func() map[string]experiment.Result {
		t.Helper()
		out := map[string]experiment.Result{}
		for _, key := range keys {
			res, err := experiment.NewRepository(conn).Results(ctx, key, now)
			if err != nil {
				t.Fatal(err)
			}
			if res.Test == nil && res.Verdict != experiment.InvalidSplit {
				t.Fatalf("%s has no result, so this test checks nothing: %+v", key, res)
			}
			out[key] = res
		}
		return out
	}
	daily := func(now time.Time) {
		t.Helper()
		if err := run(ctx, url, now, slog.New(slog.DiscardHandler)); err != nil {
			t.Fatal(err)
		}
	}
	const rows = `
		SELECT md5(string_agg(r, ',' ORDER BY r)) FROM (
			SELECT x::text AS r FROM experiment_exposures x UNION ALL SELECT v::text FROM visitor_bookings v
			UNION ALL SELECT id || ' ' || visitor_id FROM bookings WHERE visitor_id IS NOT NULL) s`
	has := func(name string) int {
		t.Helper()
		return one[int](t, conn, `
			SELECT (SELECT count(*) FROM experiment_exposures WHERE visitor_id = $1) + (SELECT count(*) FROM visitor_bookings WHERE visitor_id = $1)
			     + (SELECT count(*) FROM bookings WHERE visitor_id = $1)`, seen[name])
	}

	before := results()
	daily(now)
	if after := results(); !reflect.DeepEqual(after, before) {
		for _, key := range keys {
			if !reflect.DeepEqual(after[key], before[key]) {
				t.Errorf("%s changed from %+v to %+v", key, before[key], after[key])
			}
		}
	}
	for name, want := range map[string]int{
		"179 days": 2, "180 days": 1, "unconfirmed lately": 1, // kept
		"180 days and a second": 0, "181 days": 0, "only booked": 0, "unconfirmed": 0,
	} {
		if got := has(name); got != want {
			t.Errorf("%s: the ID is in %d rows, want %d", name, got, want)
		}
	}
	// All that one visitor did has the same new ID: their two exposures and their booking.
	if n := one[int](t, conn, `
		SELECT count(*) FROM experiment_exposures a JOIN experiment_exposures b USING (visitor_id) JOIN visitor_bookings v USING (visitor_id)
		WHERE a.exposed_at = $1 AND b.exposed_at = $2 AND v.occurred_at = $2 AND substr(visitor_id::text, 15, 1) = '8'`, old, now.Add(-day)); n != 1 {
		t.Errorf("%d visitors with an old and a new exposure and a booking, want 1", n)
	}

	// Twice on the same day changes nothing.
	unlinked := one[string](t, conn, rows)
	daily(now)
	if one[string](t, conn, rows) != unlinked {
		t.Error("a second run gave rows new IDs")
	}

	// Long after, nobody's ID is left, the simulation's included.
	daily(now.Add(200 * day))
	if n := one[int](t, conn, `
		SELECT count(*) FROM (SELECT visitor_id FROM experiment_exposures UNION ALL SELECT visitor_id FROM visitor_bookings
		                      UNION ALL SELECT visitor_id FROM bookings WHERE visitor_id IS NOT NULL) s
		WHERE substr(visitor_id::text, 15, 1) <> '8'`); n != 0 {
		t.Errorf("%d rows still have a visitor's ID", n)
	}
	if after := results(); !reflect.DeepEqual(after, before) {
		t.Error("the results changed once every ID was unlinked")
	}
}
