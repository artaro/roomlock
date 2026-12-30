package consumer

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kfake"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"

	"github.com/artaro/roomlock/api/events"
)

func strp(s string) *string { return &s }

// Spec 012 R11: the templates of section 6.5, exactly.
func TestEmail_R11_Templates(t *testing.T) {
	base := Event{
		EventID: "7d0f3c52-3c1e-4f43-9a51-1b3f0e5e9a10", BookingID: 42, UserID: 7, HotelID: 3,
		HotelName: "Riverside Inn", RoomTypeName: "Deluxe Double", CheckIn: "2031-03-01", CheckOut: "2031-03-03",
		Nights: 2, Guests: 2, TotalPrice: "3000.00", Currency: "THB", FreeCancellation: true,
	}
	confirmed := base
	confirmed.Type = events.TypeConfirmed
	oneNight := confirmed
	oneNight.Nights, oneNight.CheckOut, oneNight.FreeCancellation, oneNight.TotalPrice = 1, "2031-03-02", false, "1500.00"
	refunded := base
	refunded.Type, refunded.RefundAmount = events.TypeCancelled, strp("3000.00")
	noRefund := refunded
	noRefund.RefundAmount = nil
	crlf := confirmed
	crlf.HotelName = "Bad\r\nHotel\nName"

	for _, c := range []struct {
		name          string
		ev            Event
		kind, subject string
		body          string
	}{
		{"confirmed, 2 nights", confirmed, KindConfirmed, "Your booking at Riverside Inn is confirmed",
			"Hi,\n\nYour booking #42 is confirmed.\n\nHotel: Riverside Inn\nRoom: Deluxe Double\nCheck-in: 2031-03-01\n" +
				"Check-out: 2031-03-03 (2 nights)\nGuests: 2\nTotal paid: THB 3000.00\nFree cancellation: Yes, until the day before check-in\n\nRoomlock\n"},
		{"confirmed, 1 night", oneNight, KindConfirmed, "Your booking at Riverside Inn is confirmed",
			"Hi,\n\nYour booking #42 is confirmed.\n\nHotel: Riverside Inn\nRoom: Deluxe Double\nCheck-in: 2031-03-01\n" +
				"Check-out: 2031-03-02 (1 night)\nGuests: 2\nTotal paid: THB 1500.00\nFree cancellation: No\n\nRoomlock\n"},
		{"cancelled with a refund", refunded, KindCancelled, "Your booking at Riverside Inn is cancelled",
			"Hi,\n\nYour booking #42 at Riverside Inn, 2031-03-01 to 2031-03-03, is cancelled.\n\n" +
				"We are refunding THB 3000.00 to your card.\n\nRoomlock\n"},
		{"cancelled without a refund", noRefund, KindCancelled, "Your booking at Riverside Inn is cancelled",
			"Hi,\n\nYour booking #42 at Riverside Inn, 2031-03-01 to 2031-03-03, is cancelled.\n\n" +
				"This booking was not refundable, so no refund is due.\n\nRoomlock\n"},
	} {
		e := Render(c.ev)
		if e.Kind != c.kind || e.Subject != c.subject || e.Body != c.body {
			t.Errorf("%s:\n got %q / %q\n%q\nwant %q / %q\n%q", c.name, e.Kind, e.Subject, e.Body, c.kind, c.subject, c.body)
		}
		if e.EventID != c.ev.EventID || e.BookingID != 42 || e.UserID != 7 || e.To != "" {
			t.Errorf("%s: ids %+v", c.name, e)
		}
	}
	// Each CR and each LF in the subject becomes one space; the body keeps
	// the name as it is.
	if got := Render(crlf).Subject; got != "Your booking at Bad  Hotel Name is confirmed" {
		t.Errorf("subject with CR/LF: %q", got)
	}
}

// Spec 012 R11: one email per event, to the user's address at processing
// time, even when the event is delivered twice.
func TestEmail_R11_SendsOncePerEvent(t *testing.T) {
	f := newFixture(t, fixtureOpts{})
	topic := "r11-" + uniq()
	cluster := newCluster(t, kfake.SeedTopics(3, topic))
	user, _ := f.user()
	now := time.Now()
	b := f.book(user, day0, now, &now)
	ms := f.messages(b.ID)
	if len(ms) != 2 {
		t.Fatalf("%d events, want 2", len(ms))
	}
	// The address changes after the booking: the email goes to the new one.
	newEmail := "changed-" + strings.ToLower(f.tag) + "@consumer.test"
	_, err := f.pool.Exec(context.Background(), `UPDATE users SET email = $1 WHERE id = $2`, newEmail, user)
	f.must(err)

	produce(t, cluster.ListenAddrs(), topic, append(ms, ms...)...)
	group := "g-" + uniq()
	f.startConsumer(emailConsumer(), cluster.ListenAddrs(), topic, group)
	waitCaughtUp(t, cluster.ListenAddrs(), topic, 15*time.Second, group) // the duplicates too

	rows, err := f.pool.Query(context.Background(), `
		SELECT event_id::text, to_address, kind, subject, body FROM sent_emails WHERE booking_id = $1 ORDER BY kind DESC`, b.ID)
	f.must(err)
	type row struct{ eventID, to, kind, subject, body string }
	got, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (row, error) {
		var x row
		err := r.Scan(&x.eventID, &x.to, &x.kind, &x.subject, &x.body)
		return x, err
	})
	f.must(err)
	if len(got) != 2 {
		t.Fatalf("%d emails, want 2 (one per event)", len(got))
	}
	for i, m := range ms {
		ev, err := Decode(m.value)
		f.must(err)
		want := Render(ev)
		g := got[i]
		if g.eventID != m.eventID || g.to != newEmail || g.kind != want.Kind || g.subject != want.Subject || g.body != want.Body {
			t.Errorf("email %d: %+v, want to %s and %+v", i, g, newEmail, want)
		}
	}
}

// Spec 012 R12: after confirms and cancels, refundable and not, across two
// UTC days, the stats equal section 6.7 (c)'s query over bookings.
func TestAnalytics_R12_StatsEqualBookings(t *testing.T) {
	f := newFixture(t, fixtureOpts{})
	topic := "r12-" + uniq()
	cluster := newCluster(t, kfake.SeedTopics(3, topic))
	// A non-refundable room type next to the fixture's refundable one.
	var strict int64
	f.must(f.pool.QueryRow(context.Background(), `INSERT INTO room_types (hotel_id, name, capacity, base_price, free_cancellation)
		VALUES ($1, 'Strict room', 2, 1000, false) RETURNING id`, f.hotel).Scan(&strict))
	_, err := f.pool.Exec(context.Background(), `INSERT INTO inventory (room_type_id, night, total, price)
		SELECT $1, d::date, 50, 2100 FROM generate_series($2::date, $2::date + 29, interval '1 day') d`, strict, day0)
	f.must(err)

	dayA := time.Date(2031, 2, 1, 23, 59, 0, 0, time.UTC) // two UTC days, a minute apart
	dayB := time.Date(2031, 2, 2, 0, 1, 0, 0, time.UTC)
	var ids []int64
	for i := range 8 {
		user, _ := f.user()
		now := dayA
		if i%2 == 1 {
			now = dayB
		}
		var cancelAt *time.Time
		if i%3 == 0 {
			c := dayB.Add(time.Hour)
			cancelAt = &c
		}
		if i >= 4 {
			f.rt, strict = strict, f.rt // half on the non-refundable room
			b := f.book(user, day0.AddDate(0, 0, i), now, cancelAt)
			f.rt, strict = strict, f.rt
			ids = append(ids, b.ID)
			continue
		}
		ids = append(ids, f.book(user, day0.AddDate(0, 0, i), now, cancelAt).ID)
	}
	ms := f.messages(ids...)
	produce(t, cluster.ListenAddrs(), topic, ms...)
	f.startConsumer(analyticsConsumer(), cluster.ListenAddrs(), topic, "g-"+uniq())
	f.waitProcessed(NameAnalytics, eventIDs(ms), 15*time.Second)

	expected, missing, extra := f.statsOracle()
	if expected != 2 || missing != 0 || extra != 0 { // one row per UTC day
		t.Errorf("stats vs bookings: %d expected rows, %d missing, %d extra", expected, missing, extra)
	}
	var refunds string
	f.must(f.pool.QueryRow(context.Background(),
		`SELECT coalesce(sum(refunds_owed), 0)::text FROM booking_daily_stats WHERE hotel_id = $1`, f.hotel).Scan(&refunds))
	if refunds == "0" || refunds == "0.00" {
		t.Error("no refund was counted; the workload should include a refundable cancel")
	}
}

// runAll runs the three consumers over topic until each of them has
// handled every record in it, duplicates included, then stops them.
func (f *fixture) runAll(addrs []string, topic string) {
	f.t.Helper()
	ge, ga, gx := "e-"+uniq(), "a-"+uniq(), "x-"+uniq()
	stopE := f.startConsumer(emailConsumer(), addrs, topic, ge)
	stopA := f.startConsumer(analyticsConsumer(), addrs, topic, ga)
	stopX := f.startConsumer(experimentsConsumer(), addrs, topic, gx)
	waitCaughtUp(f.t, addrs, topic, 20*time.Second, ge, ga, gx)
	stopE()
	stopA()
	stopX()
}

// workload makes confirmed and cancelled bookings and returns their messages.
func (f *fixture) workload(n int) []msg {
	f.t.Helper()
	var ids []int64
	for i := range n {
		user, _ := f.user()
		now := time.Now()
		var cancelAt *time.Time
		if i%2 == 0 {
			cancelAt = &now
		}
		ids = append(ids, f.book(user, day0.AddDate(0, 0, i), now, cancelAt).ID)
	}
	return f.messages(ids...)
}

// Spec 012 R10: every event delivered twice, in reverse order the second
// time, gives the same emails, stats and visitors' bookings (spec 015 R6) as
// each delivered once in order.
func TestConsumers_R10_IdempotentAndOrderInsensitive(t *testing.T) {
	f := newFixture(t, fixtureOpts{})
	f.visitor = strp(testVisitor)
	cluster := newCluster(t)
	ms := f.workload(6)
	clean, messy := "r10a-"+uniq(), "r10b-"+uniq()
	admin := adminClient(t, cluster)
	_, err := admin.CreateTopic(context.Background(), 3, 1, nil, clean)
	f.must(err)
	_, err = admin.CreateTopic(context.Background(), 3, 1, nil, messy)
	f.must(err)

	produce(t, cluster.ListenAddrs(), clean, ms...)
	f.runAll(cluster.ListenAddrs(), clean)
	once := f.snapshot()

	f.resetConsumed()
	produce(t, cluster.ListenAddrs(), messy, append(slices.Clone(ms), reversed(ms)...)...)
	f.runAll(cluster.ListenAddrs(), messy)
	twice := f.snapshot()

	if !strings.Contains(strings.Join(once, "\n"), testVisitor) || !slices.Equal(once, twice) {
		t.Errorf("once in order:\n%s\ntwice, reversed:\n%s", strings.Join(once, "\n"), strings.Join(twice, "\n"))
	}
	if _, missing, extra := f.statsOracle(); missing != 0 || extra != 0 {
		t.Errorf("stats vs bookings: %d missing, %d extra", missing, extra)
	}
}

// Spec 012 R9: a batch the relay published twice (published, not marked,
// published again) changes nothing compared with a clean topic.
func TestConsumers_R9_DuplicatesChangeNothing(t *testing.T) {
	f := newFixture(t, fixtureOpts{})
	cluster := newCluster(t)
	ms := f.workload(4)
	clean, dup := "r9a-"+uniq(), "r9b-"+uniq()
	admin := adminClient(t, cluster)
	for _, topic := range []string{clean, dup} {
		_, err := admin.CreateTopic(context.Background(), 3, 1, nil, topic)
		f.must(err)
	}
	produce(t, cluster.ListenAddrs(), clean, ms...)
	f.runAll(cluster.ListenAddrs(), clean)
	want := f.snapshot()

	f.resetConsumed()
	// The relay's retry produces the whole batch again, after the first copy.
	produce(t, cluster.ListenAddrs(), dup, append(slices.Clone(ms), ms...)...)
	f.runAll(cluster.ListenAddrs(), dup)
	if got := f.snapshot(); len(want) == 0 || !slices.Equal(got, want) {
		t.Errorf("over the duplicated topic:\n%s\nover the clean one:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// Spec 012 R10: a new group starts at the earliest retained offset.
func TestConsumers_R10_NewGroupStartsAtEarliest(t *testing.T) {
	f := newFixture(t, fixtureOpts{})
	topic := "r10e-" + uniq()
	cluster := newCluster(t, kfake.SeedTopics(3, topic))
	ms := f.workload(2)
	produce(t, cluster.ListenAddrs(), topic, ms...) // before the group exists
	f.startConsumer(analyticsConsumer(), cluster.ListenAddrs(), topic, "g-"+uniq())
	f.waitProcessed(NameAnalytics, eventIDs(ms), 15*time.Second)
}

func adminClient(t *testing.T, c *kfake.Cluster) *kadm.Client {
	t.Helper()
	cl, err := kgo.NewClient(kgo.SeedBrokers(c.ListenAddrs()...))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cl.Close)
	return kadm.NewClient(cl)
}

// committed returns the group's committed offset on partition 0 of topic,
// or -1.
func committed(t *testing.T, admin *kadm.Client, group, topic string) int64 {
	t.Helper()
	resp, err := admin.FetchOffsets(context.Background(), group)
	if err != nil {
		t.Errorf("fetch offsets: %v", err) // may run on the consumer's goroutine: no Fatal
		return -2
	}
	if o, ok := resp.Lookup(topic, 0); ok && o.Err == nil {
		return o.At
	}
	return -1
}

// Spec 012 R10: offsets are committed only after the database commit; a
// failing transaction is retried with back-off and its offset stays put;
// stopping mid-batch commits only the handled records; a fetch error still
// lets the group rebalance.
func TestConsumers_R10_CommitsOnlyAfterDBCommit(t *testing.T) {
	t.Run("a failing transaction is retried and not committed", func(t *testing.T) {
		f := newFixture(t, fixtureOpts{})
		topic := "r10f-" + uniq()
		cluster := newCluster(t, kfake.SeedTopics(1, topic))
		admin := adminClient(t, cluster)
		ms := f.workload(1)[:1]
		produce(t, cluster.ListenAddrs(), topic, ms...)
		group := "g-" + uniq()

		var mu sync.Mutex
		var waits []time.Duration
		var offsetsWhileFailing []int64
		var calls atomic.Int32
		c := analyticsConsumer()
		c.Effect = func(ctx context.Context, tx pgx.Tx, ev Event) error {
			if calls.Add(1) <= 4 {
				return fmt.Errorf("database unavailable (injected)")
			}
			return AnalyticsEffect(ctx, tx, ev)
		}
		c.after = func(d time.Duration) <-chan time.Time {
			mu.Lock()
			waits = append(waits, d)
			offsetsWhileFailing = append(offsetsWhileFailing, committed(t, admin, group, topic))
			mu.Unlock()
			return time.After(time.Millisecond)
		}
		f.startConsumer(c, cluster.ListenAddrs(), topic, group)
		f.waitProcessed(NameAnalytics, eventIDs(ms), 15*time.Second)
		deadline := time.Now().Add(10 * time.Second)
		for committed(t, admin, group, topic) != 1 {
			if time.Now().After(deadline) {
				t.Fatalf("offset after success: %d, want 1", committed(t, admin, group, topic))
			}
			time.Sleep(20 * time.Millisecond)
		}
		mu.Lock()
		defer mu.Unlock()
		if want := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second}; !slices.Equal(waits, want) {
			t.Errorf("back-offs %v, want %v", waits, want)
		}
		for _, o := range offsetsWhileFailing {
			if o != -1 {
				t.Errorf("an offset (%d) was committed while the transaction failed", o)
			}
		}
		if n := f.processed(NameAnalytics, eventIDs(ms)); n != 1 {
			t.Errorf("processed %d times, want 1", n)
		}
	})

	t.Run("stopping mid-batch commits only handled records", func(t *testing.T) {
		f := newFixture(t, fixtureOpts{})
		topic := "r10s-" + uniq()
		cluster := newCluster(t, kfake.SeedTopics(1, topic))
		admin := adminClient(t, cluster)
		ms := f.workload(6) // 9 events on one partition
		produce(t, cluster.ListenAddrs(), topic, ms...)
		group := "g-" + uniq()

		var seen []string
		var mu sync.Mutex
		var stop func()
		stopping := make(chan struct{})
		c := analyticsConsumer()
		c.Effect = func(ctx context.Context, tx pgx.Tx, ev Event) error {
			mu.Lock()
			seen = append(seen, ev.EventID)
			n := len(seen)
			mu.Unlock()
			if n == 4 {
				close(stopping) // shutdown starts while this record is in hand
				time.Sleep(300 * time.Millisecond)
			}
			return AnalyticsEffect(ctx, tx, ev)
		}
		stop = f.startConsumer(c, cluster.ListenAddrs(), topic, group)
		select {
		case <-stopping:
		case <-time.After(15 * time.Second):
			t.Fatal("the consumer never reached the fourth record")
		}
		stop()
		mu.Lock()
		first := slices.Clone(seen)
		mu.Unlock()
		if got := committed(t, admin, group, topic); got != int64(len(first)) {
			t.Fatalf("committed offset %d after handling %d records, want %d", got, len(first), len(first))
		}
		if len(first) >= len(ms) {
			t.Fatalf("handled all %d records before stopping", len(first))
		}

		var rest []string
		c2 := analyticsConsumer()
		c2.Effect = func(ctx context.Context, tx pgx.Tx, ev Event) error {
			mu.Lock()
			rest = append(rest, ev.EventID)
			mu.Unlock()
			return AnalyticsEffect(ctx, tx, ev)
		}
		f.startConsumer(c2, cluster.ListenAddrs(), topic, group)
		f.waitProcessed(NameAnalytics, eventIDs(ms), 15*time.Second)
		mu.Lock()
		defer mu.Unlock()
		if want := eventIDs(ms)[len(first):]; !slices.Equal(rest, want) {
			t.Errorf("the restarted consumer got %d records, want the %d after the first %d", len(rest), len(want), len(first))
		}
		if !slices.Equal(first, eventIDs(ms)[:len(first)]) {
			t.Error("the first consumer didn't handle a prefix of the partition")
		}
	})

	t.Run("a fetch error still allows rebalancing", func(t *testing.T) {
		f := newFixture(t, fixtureOpts{})
		topic := "r10r-" + uniq()
		cluster := newCluster(t, kfake.SeedTopics(3, topic))
		group := "g-" + uniq()
		f.startConsumer(analyticsConsumer(), cluster.ListenAddrs(), topic, group)
		time.Sleep(time.Second) // the first member owns every partition

		// The next fetch fails with an error franz-go hands to the poller.
		var failed atomic.Bool
		cluster.ControlKey(int16(kmsg.Fetch), func(kreq kmsg.Request) (kmsg.Response, error, bool) {
			req := kreq.(*kmsg.FetchRequest)
			resp := req.ResponseKind().(*kmsg.FetchResponse)
			for _, rt := range req.Topics {
				st := kmsg.NewFetchResponseTopic()
				st.Topic, st.TopicID = rt.Topic, rt.TopicID
				for _, rp := range rt.Partitions {
					sp := kmsg.NewFetchResponseTopicPartition()
					sp.Partition = rp.Partition
					sp.ErrorCode = kerr.TopicAuthorizationFailed.Code
					st.Partitions = append(st.Partitions, sp)
				}
				resp.Topics = append(resp.Topics, st)
			}
			failed.Store(true)
			return resp, nil, true
		})
		deadline := time.Now().Add(10 * time.Second)
		for !failed.Load() {
			if time.Now().After(deadline) {
				t.Fatal("no fetch reached the injected error")
			}
			time.Sleep(20 * time.Millisecond)
		}

		// A second member joins: the group must rebalance and give it a share.
		assigned := make(chan struct{})
		var once sync.Once
		f.startConsumer(analyticsConsumer(), cluster.ListenAddrs(), topic, group,
			kgo.OnPartitionsAssigned(func(_ context.Context, _ *kgo.Client, m map[string][]int32) {
				if len(m[topic]) > 0 {
					once.Do(func() { close(assigned) })
				}
			}))
		select {
		case <-assigned:
		case <-time.After(20 * time.Second):
			t.Fatal("the second member got no partition within 20 s: the first one blocks the rebalance")
		}
	})
}

// poison builds message values that Decode must refuse, from a valid one.
func poisonValues(t *testing.T, valid []byte, marker string) map[string][]byte {
	t.Helper()
	with := func(edit func(m map[string]any)) []byte {
		var m map[string]any
		dec := json.NewDecoder(strings.NewReader(string(valid)))
		dec.UseNumber()
		if err := dec.Decode(&m); err != nil {
			t.Fatal(err)
		}
		m["eventId"] = "00000000-0000-4000-8000-" + fmt.Sprintf("%012d", seq.Add(1))
		edit(m)
		b, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	return map[string][]byte{
		"invalid JSON":           []byte(`{"eventId": "` + marker),
		"not an object":          []byte(`["` + marker + `"]`),
		"unknown property":       with(func(m map[string]any) { m["email"] = marker }),
		"missing property":       with(func(m map[string]any) { delete(m, "hotelId") }),
		"wrong type":             with(func(m map[string]any) { m["guests"] = marker }),
		"version 2":              with(func(m map[string]any) { m["version"] = 2 }),
		"unknown type":           with(func(m map[string]any) { m["type"] = "booking." + marker }),
		"eventId not a UUID":     with(func(m map[string]any) { m["eventId"] = marker }),
		"impossible date":        with(func(m map[string]any) { m["checkIn"] = "2026-02-30" }),
		"occurredAt in year 0":   with(func(m map[string]any) { m["occurredAt"] = "0000-01-01T00:00:00Z" }),
		"checkIn in year 0":      with(func(m map[string]any) { m["checkIn"] = "0000-01-01" }),
		"NUL in hotel name":      with(func(m map[string]any) { m["hotelName"] = marker + "\x00" }),
		"NUL in room type name":  with(func(m map[string]any) { m["roomTypeName"] = marker + "\x00" }),
		"refund on confirmed":    with(func(m map[string]any) { m["type"], m["refundAmount"] = events.TypeConfirmed, "10.00" }),
		"ID zero":                with(func(m map[string]any) { m["bookingId"] = 0 }),
		"ID above 2^63-1":        with(func(m map[string]any) { m["userId"] = json.Number("9223372036854775808") }),
		"amount too big":         with(func(m map[string]any) { m["totalPrice"] = "1234567890123.00" }),
		"hotel name with marker": with(func(m map[string]any) { m["hotelName"], m["nights"] = marker, 31 }),
	}
}

// Spec 012 R13: each unreadable message is logged once (topic, partition,
// offset, reason; never the value), changes nothing, is committed, and the
// next valid message is processed.
func TestConsumers_R13_PoisonMessagesSkipped(t *testing.T) {
	f := newFixture(t, fixtureOpts{})
	topic := "r13p-" + uniq()
	cluster := newCluster(t, kfake.SeedTopics(1, topic))
	valid := f.workload(1)[:1] // the confirmed event
	marker := "poison-marker-" + uniq()
	poison := poisonValues(t, valid[0].value, marker)
	var ms []msg
	names := make([]string, 0, len(poison))
	for name := range poison {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		ms = append(ms, msg{key: "1", value: poison[name]})
	}
	ms = append(ms, valid...)
	produce(t, cluster.ListenAddrs(), topic, ms...)

	logger, logs := newLogger()
	for _, c := range []*Consumer{emailConsumer(), analyticsConsumer(), experimentsConsumer()} {
		c.Logger = logger
		f.startConsumer(c, cluster.ListenAddrs(), topic, "g-"+c.Name+"-"+uniq())
	}
	f.waitProcessed(NameEmail, eventIDs(valid), 15*time.Second)
	f.waitProcessed(NameAnalytics, eventIDs(valid), 15*time.Second)
	f.waitProcessed(NameExperiments, eventIDs(valid), 15*time.Second)

	type line struct {
		Level, Msg, Consumer, Topic, Reason string
		Partition                           *int32
		Offset                              *int64
	}
	offsets := map[string][]int64{}
	for _, l := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var x line
		f.must(json.Unmarshal([]byte(l), &x))
		if x.Msg != "consumer skipped an unreadable message" {
			continue
		}
		if x.Level != "ERROR" || x.Topic != topic || x.Partition == nil || x.Offset == nil || x.Reason == "" {
			t.Errorf("poison log line lacks a field: %s", l)
			continue
		}
		offsets[x.Consumer] = append(offsets[x.Consumer], *x.Offset)
	}
	for _, c := range []string{NameEmail, NameAnalytics, NameExperiments} {
		want := make([]int64, len(names))
		for i := range want {
			want[i] = int64(i)
		}
		if !slices.Equal(offsets[c], want) {
			t.Errorf("%s logged poison offsets %v, want each of %v once", c, offsets[c], want)
		}
	}
	if strings.Contains(logs.String(), marker) {
		t.Error("a log line contains a poison message's value")
	}
	// Nothing changed for the poison messages: only the valid event's rows.
	var processed, emails int
	f.must(f.pool.QueryRow(context.Background(),
		`SELECT count(*) FROM processed_events WHERE event_id::text LIKE '00000000-0000-4000-8000-%'`).Scan(&processed))
	f.must(f.pool.QueryRow(context.Background(),
		`SELECT count(*) FROM sent_emails WHERE subject LIKE '%' || $1 || '%'`, marker).Scan(&emails))
	if processed != 0 || emails != 0 {
		t.Errorf("poison messages left %d processed rows and %d emails", processed, emails)
	}
}

// Spec 012 R13: an event whose booking or hotel no longer exists, and an
// email event for a missing user, are skipped with a warning naming the
// event and the reason; the next message is processed.
func TestConsumers_R13_ForeignKeyViolationSkipped(t *testing.T) {
	f := newFixture(t, fixtureOpts{})
	topic := "r13f-" + uniq()
	cluster := newCluster(t, kfake.SeedTopics(1, topic))
	valid := f.workload(1)[:1]
	edit := func(fn func(m map[string]any)) msg {
		var m map[string]any
		dec := json.NewDecoder(strings.NewReader(string(valid[0].value)))
		dec.UseNumber()
		f.must(dec.Decode(&m))
		m["eventId"] = fmt.Sprintf("00000000-0000-4000-9000-%012d", seq.Add(1))
		fn(m)
		b, err := json.Marshal(m)
		f.must(err)
		out := msg{eventID: m["eventId"].(string), key: "1", value: b}
		f.track(out)
		return out
	}
	gone := edit(func(m map[string]any) { m["bookingId"], m["hotelId"] = 9_000_000_000_001, 9_000_000_000_001 })
	noUser := edit(func(m map[string]any) { m["userId"] = 9_000_000_000_002 })
	produce(t, cluster.ListenAddrs(), topic, gone, noUser, valid[0])

	logger, logs := newLogger()
	for _, c := range []*Consumer{emailConsumer(), analyticsConsumer(), experimentsConsumer()} {
		c.Logger = logger
		f.startConsumer(c, cluster.ListenAddrs(), topic, "g-"+c.Name+"-"+uniq())
	}
	f.waitProcessed(NameEmail, eventIDs(valid), 15*time.Second)
	f.waitProcessed(NameAnalytics, eventIDs(valid), 15*time.Second)
	f.waitProcessed(NameExperiments, eventIDs(valid), 15*time.Second)

	want := map[string]string{
		NameEmail + " " + gone.eventID:     "sent_emails_booking_id_fkey",
		NameAnalytics + " " + gone.eventID: "booking_daily_stats_hotel_id_fkey",
		NameEmail + " " + noUser.eventID:   "user not found",
	}
	got := map[string]string{}
	for _, l := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var x struct {
			Level, Msg, Consumer, Reason string
			EventID                      string `json:"event_id"`
		}
		f.must(json.Unmarshal([]byte(l), &x))
		if x.Msg == "consumer skipped an event" {
			if x.Level != "WARN" {
				t.Errorf("skip line at level %s: %s", x.Level, l)
			}
			got[x.Consumer+" "+x.EventID] = x.Reason
		}
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: reason %q, want %q", k, got[k], v)
		}
	}
	// Skipped events leave nothing behind, not even processed_events.
	if n := f.processed(NameEmail, []string{gone.eventID, noUser.eventID}) + f.processed(NameAnalytics, []string{gone.eventID}); n != 0 {
		t.Errorf("%d processed_events rows for skipped events", n)
	}
	// noUser's analytics applies: the hotel exists.
	if f.processed(NameAnalytics, []string{noUser.eventID}) != 1 {
		t.Error("the analytics consumer did not apply the event whose user is missing")
	}
	// The experiments consumer needs neither the hotel nor the user, and a
	// booking that is gone has no visitor (spec 015 R6).
	if n := f.processed(NameExperiments, []string{gone.eventID, noUser.eventID}); n != 2 {
		t.Errorf("the experiments consumer applied %d of the 2 events", n)
	}
}

// Spec 012 R15: processed_events rows older than 14 days are deleted, 1,000
// per statement; newer rows are kept.
func TestWorker_R15_CleanupProcessedEvents(t *testing.T) {
	f := newFixture(t, fixtureOpts{})
	ctx := context.Background()
	prefix := fmt.Sprintf("00000000-0000-4000-a%03d-", seq.Add(1)%1000)
	_, err := f.pool.Exec(ctx, `
		INSERT INTO processed_events (consumer, event_id, processed_at)
		SELECT c, ($1 || lpad(g::text, 12, '0'))::uuid, now() - interval '15 days'
		FROM generate_series(1, 1250) g, unnest(ARRAY['email', 'analytics']) c`, prefix)
	f.must(err)
	_, err = f.pool.Exec(ctx, `
		INSERT INTO processed_events (consumer, event_id, processed_at)
		VALUES ('email', ($1 || '000000009999')::uuid, now() - interval '13 days')`, prefix)
	f.must(err)
	t.Cleanup(func() {
		_, _ = f.pool.Exec(ctx, `DELETE FROM processed_events WHERE event_id::text LIKE $1 || '%'`, prefix)
	})

	statements, deleted, err := CleanupProcessed(ctx, f.pool)
	f.must(err)
	if statements != 3 || deleted != 2500 {
		t.Errorf("cleanup: %d statements deleted %d rows, want 3 and 2500", statements, deleted)
	}
	var left int
	f.must(f.pool.QueryRow(ctx, `SELECT count(*) FROM processed_events WHERE event_id::text LIKE $1 || '%'`, prefix).Scan(&left))
	if left != 1 {
		t.Errorf("%d rows left, want only the 13-day-old one", left)
	}
}

// Spec 012 R20: relay and worker logs, over a run with poison messages that
// carry the forbidden values, contain the expected lines and none of those
// values.
func TestConsumers_R20_NoSecretsLogged(t *testing.T) {
	f := newFixture(t, fixtureOpts{relay: true})
	topic := "r20-" + uniq()
	cluster := newCluster(t, kfake.SeedTopics(3, topic))
	logger, logs := newLogger()
	stopRelay := startRelay(t, f.pool, cluster.ListenAddrs(), topic, logger)

	user, email := f.user()
	now := time.Now()
	b := f.book(user, day0, now, &now)
	ms := f.messages(b.ID)
	var forbidden []string
	var paymentKey, chargeRef, refundRef, bookingKey, holdKey, method, hash string
	f.must(f.pool.QueryRow(context.Background(), `
		SELECT b.payment_key::text, b.charge_ref, coalesce(b.refund_ref, ''), b.idempotency_key, h.idempotency_key,
		       b.payment_method, u.password_hash
		FROM bookings b JOIN holds h ON h.id = b.hold_id JOIN users u ON u.id = b.user_id
		WHERE b.id = $1`, b.ID).Scan(&paymentKey, &chargeRef, &refundRef, &bookingKey, &holdKey, &method, &hash))
	for _, v := range []string{email, paymentKey, chargeRef, refundRef, bookingKey, holdKey, method, hash, "session-token-" + f.tag} {
		if v != "" {
			forbidden = append(forbidden, v)
		}
	}
	// Poison messages carrying each forbidden value, as a value and as a
	// property name.
	var poison []msg
	for _, v := range forbidden {
		poison = append(poison,
			msg{key: "1", value: []byte(`{"cookie": "` + v + `", "type": "booking.confirmed"`)},
			msg{key: "1", value: []byte(`{"eventId": "` + v + `", "version": 1}`)},
			msg{key: "1", value: []byte(`{"` + v + `": 1}`)})
	}
	produce(t, cluster.ListenAddrs(), topic, poison...)

	var stops []func()
	var groups []string
	for _, c := range []*Consumer{emailConsumer(), analyticsConsumer()} {
		c.Logger = logger
		g := "g-" + c.Name + "-" + uniq()
		groups = append(groups, g)
		stops = append(stops, f.startConsumer(c, cluster.ListenAddrs(), topic, g))
	}
	f.waitProcessed(NameEmail, eventIDs(ms), 20*time.Second)
	f.waitProcessed(NameAnalytics, eventIDs(ms), 20*time.Second)
	stopRelay() // nothing more reaches the topic
	waitCaughtUp(t, cluster.ListenAddrs(), topic, 20*time.Second, groups...)
	for _, stop := range stops {
		stop()
	}

	out := logs.String()
	for _, want := range []string{"outbox events published", "consumer applied an event", "consumer skipped an unreadable message"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q line in the logs", want)
		}
	}
	for i, v := range forbidden {
		if strings.Contains(out, v) {
			t.Errorf("forbidden value %d appears in the logs", i)
		}
	}
	if n := strings.Count(out, `"msg":"consumer skipped an unreadable message"`); n != 2*len(poison) {
		t.Errorf("%d poison lines, want %d (each message, each consumer)", n, 2*len(poison))
	}
}
