package httpapi

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/artaro/roomlock/api/events"
	"github.com/artaro/roomlock/api/internal/consumer"
)

// Spec 017 R24: DELETE /experiments/visitor leaves no row with the visitor's ID, keeps
// their exposures and bookings together under one new ID, and touches nobody else's. A
// booking event that is delivered again doesn't bring the ID back.
func TestUnlink_R24_Visitor(t *testing.T) {
	it := newHoldIntegration(t, true)
	ctx := context.Background()
	_, admin := it.user("admin")
	first, second := it.newExperiment(admin), it.newExperiment(admin)
	rt := it.roomType(2, 20, 3, "100.00")
	_, token := it.user("guest")

	// deliver hands the booking's event to the worker's experiments consumer.
	deliver := func(id int64) {
		t.Helper()
		var ev consumer.Event
		var at time.Time
		it.must(it.pool.QueryRow(ctx, `
			SELECT o.event_id::text, b.confirmed_at FROM outbox_events o JOIN bookings b ON b.id = $1
			WHERE o.booking_id = $1 AND o.event_type = $2`, id, events.TypeConfirmed).Scan(&ev.EventID, &at))
		ev.Type, ev.BookingID, ev.OccurredAt = events.TypeConfirmed, id, at.Format(time.RFC3339Nano)
		it.must(pgx.BeginFunc(ctx, it.pool, func(tx pgx.Tx) error { return consumer.ExperimentsEffect(ctx, tx, ev) }))
	}
	leaver, stayer := newVisitor(), newVisitor()
	visitors := []string{leaver, stayer}
	t.Cleanup(func() {
		_, _ = it.pool.Exec(ctx, `DELETE FROM visitor_bookings WHERE visitor_id::text = ANY($1)`, visitors)
	})
	bookings := map[string]int64{}
	for _, visitor := range visitors {
		for _, experiment := range []string{first, second} {
			if rec := expose(experiment, visitor).do(it.h); rec.Code != http.StatusNoContent {
				t.Fatalf("expose: %d %s", rec.Code, rec.Body)
			}
		}
		header := visitorHeader(visitor)
		header.Set("Idempotency-Key", visitor)
		rec := postBooking(token, bookJSON(it.newHold(token, rt, 3), "pm_card_ok"), header).do(it.h)
		if rec.Code != http.StatusCreated {
			t.Fatalf("book: %d %s", rec.Code, rec.Body)
		}
		bookings[visitor] = decodeBooking(t, rec.Body.Bytes()).ID
		deliver(bookings[visitor])
	}

	// rows counts what is stored under an ID: exposures, visitor bookings, bookings.
	type rows struct{ exposures, visitorBookings, bookings int }
	stored := func(id string) (r rows) {
		t.Helper()
		it.must(it.pool.QueryRow(ctx, `
			SELECT (SELECT count(*) FROM experiment_exposures WHERE visitor_id = $1),
			       (SELECT count(*) FROM visitor_bookings WHERE visitor_id = $1),
			       (SELECT count(*) FROM bookings WHERE visitor_id = $1)`, id).Scan(&r.exposures, &r.visitorBookings, &r.bookings))
		return r
	}
	all := rows{2, 1, 1}
	if got := stored(leaver); got != all {
		t.Fatalf("before: %+v, want %+v, or this test checks nothing", got, all)
	}

	for name, ids := range badVisitorIDs {
		rec := unlink(ids...).do(it.h)
		if e := decodeError(t, rec.Body); rec.Code != 400 || e.Details == nil || e.Details.Field != "X-Visitor-Id" {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	if rec := unlink(newVisitor()).do(it.h); rec.Code != http.StatusNoContent {
		t.Errorf("unknown ID: %d %s", rec.Code, rec.Body)
	}
	if stored(leaver) != all || stored(stayer) != all {
		t.Errorf("another request changed %+v, %+v", stored(leaver), stored(stayer))
	}

	before := it.exposures(first)
	for range 2 { // again is the same
		rec := unlink(leaver).do(it.h)
		if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
			t.Fatalf("unlink: %d %s", rec.Code, rec.Body)
		}
		deliver(bookings[leaver])
		if got := stored(leaver); got != (rows{}) {
			t.Errorf("after: %+v, want nothing", got)
		}
	}
	if got := stored(stayer); got != all {
		t.Errorf("the other visitor has %+v, want %+v", got, all)
	}

	// The same exposures, under one ID that isn't a visitor's.
	unlinked := func(experiment string) (id, rest string) {
		t.Helper()
		for _, row := range it.exposures(experiment) {
			if id, rest, _ := strings.Cut(row, " "); id != stayer {
				return id, rest
			}
		}
		t.Fatal("the exposure is gone")
		return "", ""
	}
	id, rest := unlinked(first)
	visitors = append(visitors, id)
	if other, _ := unlinked(second); other != id {
		t.Errorf("two new IDs, %s and %s", id, other)
	}
	if id[14] != '8' || !slices.Contains(before, leaver+" "+rest) {
		t.Errorf("exposure %s %s, want version 8 and the rest as in %v", id, rest, before)
	}
	if got, want := stored(id), (rows{2, 1, 0}); got != want {
		t.Errorf("the new ID has %+v, want %+v", got, want)
	}
}
