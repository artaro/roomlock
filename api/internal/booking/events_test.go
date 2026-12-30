package booking

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/artaro/roomlock/api/events"
)

// messageSQL is how spec 012's relay reads a row (section 6.4): the payload
// plus eventId, type and version.
const messageSQL = `
SELECT event_type,
       (payload || jsonb_build_object('eventId', event_id, 'type', event_type, 'version', 1))::text AS message_text
FROM outbox_events WHERE booking_id = $1 ORDER BY id`

type outboxMessage struct {
	Type string
	JSON string
}

func (f *fixture) messages(bookingID int64) []outboxMessage {
	f.t.Helper()
	rows, err := f.pool.Query(context.Background(), messageSQL, bookingID)
	f.must(err)
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (outboxMessage, error) {
		var m outboxMessage
		err := r.Scan(&m.Type, &m.JSON)
		return m, err
	})
	f.must(err)
	return out
}

// eventTypes lists a booking's outbox event types in id order.
func (f *fixture) eventTypes(bookingID int64) []string {
	f.t.Helper()
	var types []string
	for _, m := range f.messages(bookingID) {
		types = append(types, m.Type)
	}
	return types
}

func sameTypes(got []string, want ...string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

// Spec 012 R1: the event tables refuse impossible rows, cascade with
// bookings and hotels, keep processed_events, and the down migration drops
// them.
func TestMigration_R1_EventsSchemaAndConstraints(t *testing.T) {
	pool := exclusivePool(t)
	ctx := context.Background()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		_, err := tx.Exec(ctx, sql, args...)
		must(err)
	}

	var userID, hotelID, bookingID int64
	must(tx.QueryRow(ctx, `INSERT INTO users (email, password_hash) VALUES ('r1@events.test', 'x') RETURNING id`).Scan(&userID))
	must(tx.QueryRow(ctx, `INSERT INTO hotels (name, city, stars) VALUES ('R1', 'TestCity-R1-events', 3) RETURNING id`).Scan(&hotelID))
	must(tx.QueryRow(ctx, `
		WITH rt AS (INSERT INTO room_types (hotel_id, name, capacity, base_price) VALUES ($1, 'R1', 2, 100) RETURNING id),
		     h AS (INSERT INTO holds (user_id, room_type_id, check_in, check_out, guests, total_price, status, idempotency_key, created_at, expires_at)
		           SELECT $2, id, '2031-03-01', '2031-03-03', 2, 300, 'booked', 'h1', now(), now() + interval '10 minutes' FROM rt
		           RETURNING id)
		INSERT INTO bookings (user_id, hold_id, status, payment_method, total_price, free_cancellation,
		                      idempotency_key, charge_ref, created_at, confirmed_at)
		SELECT $2, id, 'confirmed', 'pm_card_ok', 300, true, 'b1', 'ch_fake_1', now(), now() FROM h
		RETURNING id`, hotelID, userID).Scan(&bookingID))

	const ev = `INSERT INTO outbox_events (event_type, booking_id, payload) VALUES ($1, $2, $3::jsonb)`
	exec(ev, events.TypeConfirmed, bookingID, `{}`)
	for _, tc := range []struct {
		name, code string
		sql        string
		args       []any
	}{
		{"second event of one type", "23505", ev, []any{events.TypeConfirmed, bookingID, `{}`}},
		{"unknown event type", "23514", ev, []any{"booking.failed", bookingID, `{}`}},
		{"payload not an object", "23514", ev, []any{events.TypeCancelled, bookingID, `[]`}},
		{"event for a missing booking", "23503", ev, []any{events.TypeCancelled, int64(-1), `{}`}},
		{"negative publish attempts", "23514", `UPDATE outbox_events SET publish_attempts = -1 WHERE booking_id = $1`, []any{bookingID}},
		{"unknown consumer", "23514", `INSERT INTO processed_events (consumer, event_id) VALUES ('billing', gen_random_uuid())`, nil},
		{"unknown email kind", "23514", `INSERT INTO sent_emails (event_id, booking_id, user_id, to_address, kind, subject, body)
			VALUES (gen_random_uuid(), $1, $2, 'a@b.test', 'welcome', 's', 'b')`, []any{bookingID, userID}},
		{"email for a missing booking", "23503", `INSERT INTO sent_emails (event_id, booking_id, user_id, to_address, kind, subject, body)
			VALUES (gen_random_uuid(), -1, $1, 'a@b.test', 'booking_confirmed', 's', 'b')`, []any{userID}},
		{"negative stats", "23514", `INSERT INTO booking_daily_stats (day, hotel_id, confirmed) VALUES ('2031-03-01', $1, -1)`, []any{hotelID}},
		{"stats for a missing hotel", "23503", `INSERT INTO booking_daily_stats (day, hotel_id) VALUES ('2031-03-01', -1)`, nil},
	} {
		if got := failsIn(t, tx, tc.sql, tc.args...); got != tc.code {
			t.Errorf("%s: code %q, want %q", tc.name, got, tc.code)
		}
	}

	var eventID string
	must(tx.QueryRow(ctx, `SELECT event_id::text FROM outbox_events WHERE booking_id = $1`, bookingID).Scan(&eventID))
	exec(`INSERT INTO processed_events (consumer, event_id) VALUES ('email', $1), ('analytics', $1)`, eventID)
	if got := failsIn(t, tx, `INSERT INTO processed_events (consumer, event_id) VALUES ('email', $1)`, eventID); got != "23505" {
		t.Errorf("event processed twice by one consumer: code %q, want 23505", got)
	}
	const mail = `INSERT INTO sent_emails (event_id, booking_id, user_id, to_address, kind, subject, body)
		VALUES ($1, $2, $3, 'r1@events.test', 'booking_confirmed', 's', 'b')`
	exec(mail, eventID, bookingID, userID)
	if got := failsIn(t, tx, mail, eventID, bookingID, userID); got != "23505" {
		t.Errorf("second email for one event: code %q, want 23505", got)
	}
	exec(`INSERT INTO booking_daily_stats (day, hotel_id, confirmed, confirmed_revenue) VALUES ('2031-03-01', $1, 1, 300)`, hotelID)
	// A user who owns only an email, so the refusal can come only from
	// sent_emails.user_id (holds and bookings also restrict deletes).
	var mailUserID int64
	must(tx.QueryRow(ctx, `INSERT INTO users (email, password_hash) VALUES ('r1-mail@events.test', 'x') RETURNING id`).Scan(&mailUserID))
	exec(`INSERT INTO sent_emails (event_id, booking_id, user_id, to_address, kind, subject, body)
		VALUES (gen_random_uuid(), $1, $2, 'r1-mail@events.test', 'booking_cancelled', 's', 'b')`, bookingID, mailUserID)
	if got := failsIn(t, tx, `DELETE FROM users WHERE id = $1`, mailUserID); got != "23503" {
		t.Errorf("deleting a user with emails: code %q, want 23503", got)
	}

	// Deleting the hotel cascades through bookings to events and emails, and
	// to the stats; processed_events has no foreign key and stays.
	exec(`DELETE FROM hotels WHERE id = $1`, hotelID)
	var outbox, mails, stats, processed int
	must(tx.QueryRow(ctx, `
		SELECT (SELECT count(*) FROM outbox_events WHERE booking_id = $1),
		       (SELECT count(*) FROM sent_emails WHERE booking_id = $1),
		       (SELECT count(*) FROM booking_daily_stats WHERE hotel_id = $2),
		       (SELECT count(*) FROM processed_events WHERE event_id = $3)`,
		bookingID, hotelID, eventID).Scan(&outbox, &mails, &stats, &processed))
	if outbox != 0 || mails != 0 || stats != 0 || processed != 2 {
		t.Errorf("after deleting the hotel: %d events, %d emails, %d stats, %d processed; want 0, 0, 0, 2",
			outbox, mails, stats, processed)
	}

	// Spec 015's migration changes processed_events, so it goes down first.
	down8, err := os.ReadFile("../../migrations/000008_experiments.down.sql")
	must(err)
	down, err := os.ReadFile("../../migrations/000006_events.down.sql")
	must(err)
	exec(string(down8))
	exec(string(down))
	var left int
	must(tx.QueryRow(ctx, `SELECT count(*) FROM pg_tables WHERE tablename IN
		('outbox_events', 'processed_events', 'sent_emails', 'booking_daily_stats')`).Scan(&left))
	if left != 0 {
		t.Errorf("%d tables left after the down migration", left)
	}
}

// Spec 012 R2: confirming (request path or reconciler) and cancelling each
// write exactly one event; replays, declines, given-up payments and a
// confirmation that finds the booking already finished write none.
func TestEvents_R2_OneEventPerTransition(t *testing.T) {
	lockExpiry(t)
	f := newFixture(t)
	ctx := context.Background()
	now := time.Now()
	rt := f.roomType(10, day(0), day(3), "100.00", true)

	t.Run("request path, replays and cancel", func(t *testing.T) {
		u := f.user()
		h := f.hold(u, rt, now)
		in := BookInput{UserID: u, HoldID: h.ID, PaymentMethod: "pm_card_ok", IdempotencyKey: newKey()}
		res, err := f.svc.Book(ctx, in, now)
		f.must(err)
		id := res.Booking.ID
		if got := f.eventTypes(id); !sameTypes(got, events.TypeConfirmed) {
			t.Fatalf("after Book: %v", got)
		}
		if _, err := f.svc.Book(ctx, in, now); err != nil {
			t.Fatal(err)
		}
		// A confirmation that finds the booking no longer pending changes nothing.
		f.must(f.svc.confirm(ctx, id, "ch_late", now))
		if got := f.eventTypes(id); !sameTypes(got, events.TypeConfirmed) {
			t.Errorf("after a replay and a late confirm: %v", got)
		}
		for i := 0; i < 2; i++ {
			if _, err := f.svc.Cancel(ctx, id, u, now); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := f.svc.Book(ctx, in, now); err != nil { // replay of a cancelled booking
			t.Fatal(err)
		}
		if got := f.eventTypes(id); !sameTypes(got, events.TypeConfirmed, events.TypeCancelled) {
			t.Errorf("after two cancels and a replay: %v", got)
		}
	})

	t.Run("decline and given-up payment write nothing", func(t *testing.T) {
		u := f.user()
		declined := f.book(u, f.hold(u, rt, now).ID, "pm_card_declined", now).Booking
		in := BookInput{UserID: u, HoldID: f.hold(u, rt, now).ID, PaymentMethod: "pm_provider_down", IdempotencyKey: newKey()}
		pending, err := f.svc.Book(ctx, in, now)
		f.must(err)
		f.must(f.svc.fail(ctx, pending.Booking.ID, FailureProviderUnavailable)) // what R8 does on the 5th attempt
		if _, err := f.svc.Book(ctx, in, now); err != nil {                     // replay of the failed booking
			t.Fatal(err)
		}
		for _, id := range []int64{declined.ID, pending.Booking.ID} {
			if got := f.eventTypes(id); len(got) != 0 {
				t.Errorf("booking %d: events %v, want none", id, got)
			}
		}
	})

	t.Run("reconciler", func(t *testing.T) {
		u := f.user()
		id := f.book(u, f.hold(u, rt, pinned).ID, "pm_card_timeout", pinned).Booking.ID
		if got := f.eventTypes(id); len(got) != 0 {
			t.Fatalf("pending booking has events %v", got)
		}
		for {
			n, err := f.svc.Reconcile(ctx, pinned.Add(PaymentGrace), 20)
			f.must(err)
			if n == 0 {
				break
			}
		}
		if got := f.eventTypes(id); !sameTypes(got, events.TypeConfirmed) {
			t.Errorf("after Reconcile: %v", got)
		}
	})
}

// message is section 6.3's message, decoded for comparison.
type message struct {
	EventID          string  `json:"eventId"`
	Type             string  `json:"type"`
	Version          int     `json:"version"`
	OccurredAt       string  `json:"occurredAt"`
	BookingID        int64   `json:"bookingId"`
	UserID           int64   `json:"userId"`
	HotelID          int64   `json:"hotelId"`
	HotelName        string  `json:"hotelName"`
	RoomTypeID       int64   `json:"roomTypeId"`
	RoomTypeName     string  `json:"roomTypeName"`
	CheckIn          string  `json:"checkIn"`
	CheckOut         string  `json:"checkOut"`
	Nights           int     `json:"nights"`
	Guests           int     `json:"guests"`
	TotalPrice       string  `json:"totalPrice"`
	Currency         string  `json:"currency"`
	FreeCancellation bool    `json:"freeCancellation"`
	RefundAmount     *string `json:"refundAmount"`
}

// Spec 012 R3: every message validates against the schema, and its fields
// equal GET /bookings/{id}'s (getBooking) for the same booking.
func TestEvents_R3_PayloadMatchesBookingAndSchema(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	now := time.Now()
	refundable := f.roomType(5, day(0), day(3), "100.00", true)
	nonRefundable := f.roomType(5, day(0), day(3), "150.00", false)
	free := f.roomType(5, day(0), day(3), "0.00", true)

	for _, tc := range []struct {
		name       string
		rt         int64
		wantRefund *string
	}{
		{"refundable", refundable, ptr("300.00")},
		{"not refundable", nonRefundable, nil},
		{"zero total", free, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := f.user()
			id := f.book(u, f.hold(u, tc.rt, now).ID, "pm_card_ok", now).Booking.ID
			if _, err := f.svc.Cancel(ctx, id, u, now); err != nil {
				t.Fatal(err)
			}
			b, err := getBooking(ctx, f.pool, id, u)
			f.must(err)
			msgs := f.messages(id)
			if len(msgs) != 2 {
				t.Fatalf("%d messages, want 2", len(msgs))
			}
			for _, raw := range msgs {
				if err := events.Validate([]byte(raw.JSON)); err != nil {
					t.Errorf("%s does not validate: %v\n%s", raw.Type, err, raw.JSON)
				}
				var m message
				f.must(json.Unmarshal([]byte(raw.JSON), &m))
				if m.BookingID != b.ID || m.UserID != u || m.HotelID != b.HotelID || m.RoomTypeID != b.RoomTypeID ||
					m.HotelName != b.HotelName || m.RoomTypeName != b.RoomTypeName ||
					m.CheckIn != b.CheckIn.Format(time.DateOnly) || m.CheckOut != b.CheckOut.Format(time.DateOnly) ||
					m.Nights != b.Nights || m.Guests != b.Guests || m.TotalPrice != b.TotalPrice ||
					m.FreeCancellation != b.FreeCancellation || m.Currency != "THB" || m.Version != 1 || m.Type != raw.Type {
					t.Errorf("%s message %+v does not match booking %+v", raw.Type, m, b)
				}
				switch m.Type {
				case events.TypeConfirmed:
					if m.OccurredAt != b.ConfirmedAt.Format(time.RFC3339) || m.RefundAmount != nil {
						t.Errorf("confirmed: occurredAt %s refundAmount %v; want %s and null",
							m.OccurredAt, m.RefundAmount, b.ConfirmedAt.Format(time.RFC3339))
					}
				case events.TypeCancelled:
					if m.OccurredAt != b.CancelledAt.Format(time.RFC3339) {
						t.Errorf("cancelled: occurredAt %s, want %s", m.OccurredAt, b.CancelledAt.Format(time.RFC3339))
					}
					if !sameRefund(m.RefundAmount, tc.wantRefund) || (b.Refund == nil) != (tc.wantRefund == nil) ||
						(b.Refund != nil && b.Refund.Amount != *m.RefundAmount) {
						t.Errorf("cancelled: refundAmount %v, booking refund %+v, want %v", m.RefundAmount, b.Refund, tc.wantRefund)
					}
				}
			}
			// The key is never absent, even when null (P3).
			if !strings.Contains(msgs[0].JSON, `"refundAmount": null`) {
				t.Errorf("confirmed message has no explicit null refundAmount: %s", msgs[0].JSON)
			}
		})
	}
}

func ptr(s string) *string { return &s }

func sameRefund(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// Spec 012 R4: the event and the change commit or roll back together.
func TestEvents_R4_EventAndChangeCommitTogether(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	now := time.Now()
	rt := f.roomType(5, day(0), day(3), "100.00", true)
	errInjected := errors.New("injected after the event")

	failAfter := func(_ context.Context, _ pgx.Tx, stage string) error {
		if stage == stageAfterEvent {
			return errInjected
		}
		return nil
	}
	// duplicate makes the outbox INSERT itself fail: the hook writes the same
	// (booking_id, event_type) first, inside the same transaction.
	duplicate := func(eventType string) func(context.Context, pgx.Tx, string) error {
		return func(ctx context.Context, tx pgx.Tx, stage string) error {
			if stage != stageBeforeEvent {
				return nil
			}
			_, err := tx.Exec(ctx, `
				INSERT INTO outbox_events (event_type, booking_id, payload)
				SELECT $2, id, '{}' FROM bookings WHERE id = (SELECT max(id) FROM bookings WHERE user_id = $1)`,
				f.userIDs[len(f.userIDs)-1], eventType)
			return err
		}
	}

	for _, tc := range []struct {
		name  string
		hook  func(context.Context, pgx.Tx, string) error
		check func(error) bool
	}{
		{"fails after the INSERT", failAfter, func(err error) bool { return errors.Is(err, errInjected) }},
		{"the INSERT fails", duplicate(events.TypeConfirmed), isUniqueViolation},
	} {
		t.Run("confirm: "+tc.name, func(t *testing.T) {
			u := f.user()
			h := f.hold(u, rt, now)
			f.svc.eventHook = tc.hook
			_, err := f.svc.Book(ctx, BookInput{UserID: u, HoldID: h.ID, PaymentMethod: "pm_card_ok", IdempotencyKey: newKey()}, now)
			f.svc.eventHook = nil
			if !tc.check(err) {
				t.Fatalf("Book: %v", err)
			}
			list, err := f.svc.List(ctx, u)
			f.must(err)
			if len(list) != 1 {
				t.Fatalf("after a failed confirm: %d bookings, want 1", len(list))
			}
			if events := f.eventTypes(list[0].ID); list[0].Status != StatusPending || len(events) != 0 {
				t.Errorf("after a failed confirm: %+v, events %v", list[0], events)
			}
		})
	}
	// Both confirm cases left one pending booking each, holding a room.
	f.expectNights(rt, 2, 0)

	tc := []struct {
		name  string
		hook  func(context.Context, pgx.Tx, string) error
		check func(error) bool
	}{
		{"fails after the INSERT", failAfter, func(err error) bool { return errors.Is(err, errInjected) }},
		{"the INSERT fails", duplicate(events.TypeCancelled), isUniqueViolation},
	}
	for _, c := range tc {
		t.Run("cancel: "+c.name, func(t *testing.T) {
			u := f.user()
			id := f.book(u, f.hold(u, rt, now).ID, "pm_card_ok", now).Booking.ID
			f.svc.eventHook = c.hook
			_, err := f.svc.Cancel(ctx, id, u, now)
			f.svc.eventHook = nil
			if !c.check(err) {
				t.Fatalf("Cancel: %v", err)
			}
			b, err := getBooking(ctx, f.pool, id, u)
			f.must(err)
			if b.Status != StatusConfirmed || b.Refund != nil || !sameTypes(f.eventTypes(id), events.TypeConfirmed) {
				t.Errorf("after a failed cancel: %+v, events %v", b, f.eventTypes(id))
			}
			if n := f.refunds(id); n != 0 {
				t.Errorf("%d refunds after a failed cancel", n)
			}
		})
	}
	f.expectNights(rt, 2, 2)
	f.checkInvariant(rt)
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// Spec 012 R5: under spec 010's concurrency tests, events match transitions
// one to one.
func TestEvents_R5_ConcurrencyMatchesTransitions(t *testing.T) {
	lockExpiry(t)
	f := newFixture(t)
	ctx := context.Background()
	now := time.Now()

	t.Run("20 same-key bookings", func(t *testing.T) {
		rt := f.roomType(3, day(0), day(3), "100.00", true)
		u := f.user()
		h := f.hold(u, rt, now)
		concurrently(20, func(int) {
			_, _ = f.svc.Book(ctx, BookInput{UserID: u, HoldID: h.ID, PaymentMethod: "pm_card_ok", IdempotencyKey: "one-click"}, now)
		})
		list, err := f.svc.List(ctx, u)
		f.must(err)
		if len(list) != 1 || !sameTypes(f.eventTypes(list[0].ID), events.TypeConfirmed) {
			t.Errorf("bookings %+v", list)
		}
	})

	t.Run("20 concurrent cancels", func(t *testing.T) {
		rt := f.roomType(3, day(0), day(3), "100.00", true)
		u := f.user()
		id := f.book(u, f.hold(u, rt, now).ID, "pm_card_ok", now).Booking.ID
		concurrently(20, func(int) { _, _ = f.svc.Cancel(ctx, id, u, now) })
		if got := f.eventTypes(id); !sameTypes(got, events.TypeConfirmed, events.TypeCancelled) {
			t.Errorf("events %v", got)
		}
	})

	t.Run("3 reconcilers over 15 bookings", func(t *testing.T) {
		rt := f.roomType(20, day(0), day(3), "100.00", true)
		users := f.users(15)
		ids := make([]int64, 15)
		for i, u := range users {
			ids[i] = f.book(u, f.hold(u, rt, pinned).ID, "pm_card_timeout", pinned).Booking.ID
		}
		concurrently(3, func(int) {
			for {
				n, err := f.svc.Reconcile(ctx, pinned.Add(PaymentGrace), 5)
				if err != nil || n == 0 {
					return
				}
			}
		})
		if n := f.count(`SELECT count(*)::int FROM outbox_events WHERE booking_id = ANY($1) AND event_type = $2`,
			ids, events.TypeConfirmed); n != 15 {
			t.Errorf("%d booking.confirmed events, want 15", n)
		}
	})

	t.Run("mixed workload", func(t *testing.T) {
		rts := mixedWorkload(t, f)
		for _, c := range []struct{ eventType, column string }{
			{events.TypeConfirmed, "confirmed_at"},
			{events.TypeCancelled, "cancelled_at"},
		} {
			transitions := f.count(`SELECT count(*)::int FROM bookings b JOIN holds h ON h.id = b.hold_id
				WHERE h.room_type_id = ANY($1) AND b.`+c.column+` IS NOT NULL`, rts)
			evs := f.count(`SELECT count(*)::int FROM outbox_events o JOIN bookings b ON b.id = o.booking_id
				JOIN holds h ON h.id = b.hold_id WHERE h.room_type_id = ANY($1) AND o.event_type = $2`, rts, c.eventType)
			if transitions != evs || transitions == 0 {
				t.Errorf("%s: %d events for %d transitions", c.eventType, evs, transitions)
			}
		}
	})
}

// Spec 012 R17: the outbox INSERT comes after every hold, booking and
// inventory lock of its transaction.
func TestEvents_R17_OutboxInsertIsLastLock(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	now := time.Now()
	rt := f.roomType(5, day(0), day(3), "100.00", true)
	other, err := f.pool.Acquire(ctx)
	f.must(err)
	defer other.Release()

	// The hook runs inside the confirming, then the cancelling, transaction.
	var checked int
	f.svc.eventHook = func(ctx context.Context, tx pgx.Tx, stage string) error {
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*)::int FROM outbox_events o JOIN bookings b ON b.id = o.booking_id
			JOIN holds h ON h.id = b.hold_id WHERE h.room_type_id = $1`, rt).Scan(&n); err != nil {
			return err
		}
		// checked counts the INSERTs started so far, so it equals the events
		// both just before an INSERT and just after it.
		if n != checked {
			t.Errorf("%s: %d events, want %d", stage, n, checked)
		}
		if stage != stageBeforeEvent {
			return nil
		}
		checked++
		// Already locked by this transaction: the hold, the booking and the
		// stay's inventory rows. Another connection can't take any of them.
		for name, sql := range map[string]string{
			"inventory": `SELECT 1 FROM inventory WHERE room_type_id = $1 AND night = $2 FOR UPDATE NOWAIT`,
			"hold":      `SELECT 1 FROM holds WHERE room_type_id = $1 AND check_in = $2 AND status = 'booked' FOR UPDATE NOWAIT`,
		} {
			if _, err := other.Exec(ctx, sql, rt, day(0)); !isLockNotAvailable(err) {
				t.Errorf("%s before the outbox INSERT: %v, want 55P03", name, err)
			}
		}
		return nil
	}
	u := f.user()
	id := f.book(u, f.hold(u, rt, now).ID, "pm_card_ok", now).Booking.ID
	if _, err := f.svc.Cancel(ctx, id, u, now); err != nil {
		t.Fatal(err)
	}
	f.svc.eventHook = nil
	if checked != 2 {
		t.Errorf("hook ran before %d INSERTs, want 2 (confirm and cancel)", checked)
	}
}

func isLockNotAvailable(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "55P03"
}

// Spec 012 R20: messages hold only the schema's properties and none of the
// booking's secrets.
func TestEvents_R20_PayloadHasOnlyAllowedFields(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	now := time.Now()
	rt := f.roomType(5, day(0), day(3), "100.00", true)
	u := f.user()
	const passwordHash = "$argon2id$v=19$m=19456,t=2,p=1$r20-salt$r20-hash"
	_, err := f.pool.Exec(ctx, `UPDATE users SET password_hash = $2 WHERE id = $1`, u, passwordHash)
	f.must(err)
	idem := "r20-idem-" + newKey()
	res, err := f.svc.Book(ctx, BookInput{UserID: u, HoldID: f.hold(u, rt, now).ID, PaymentMethod: "pm_card_ok", IdempotencyKey: idem}, now)
	f.must(err)
	id := res.Booking.ID
	if _, err := f.svc.Cancel(ctx, id, u, now); err != nil {
		t.Fatal(err)
	}

	var email, paymentKey, chargeRef, refundRef string
	f.must(f.pool.QueryRow(ctx, `
		SELECT u.email, b.payment_key::text, b.charge_ref, b.refund_ref
		FROM bookings b JOIN users u ON u.id = b.user_id WHERE b.id = $1`, id).Scan(&email, &paymentKey, &chargeRef, &refundRef))
	forbidden := []string{email, passwordHash, "pm_card_ok", paymentKey, chargeRef, refundRef, idem,
		"Cookie", "Set-Cookie", "roomlock_session", "password", "payment_method", "idempotency"}
	msgs := f.messages(id)
	if len(msgs) != 2 {
		t.Fatalf("%d messages, want 2", len(msgs))
	}
	for _, m := range msgs {
		if err := events.Validate([]byte(m.JSON)); err != nil { // additionalProperties: false
			t.Errorf("%s: %v", m.Type, err)
		}
		var keys map[string]any
		f.must(json.Unmarshal([]byte(m.JSON), &keys))
		if len(keys) != 18 {
			t.Errorf("%s has %d properties, want 18", m.Type, len(keys))
		}
		for _, v := range forbidden {
			if strings.Contains(m.JSON, v) {
				t.Errorf("%s message contains %q", m.Type, v)
			}
		}
	}
}
