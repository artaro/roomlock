package outbox

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kfake"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"

	"github.com/artaro/roomlock/api/events"
	"github.com/artaro/roomlock/api/internal/httpapi"
)

// header is the part of a message value the relay adds to the payload.
type header struct {
	EventID string `json:"eventId"`
	Type    string `json:"type"`
	Version int    `json:"version"`
}

func decodeHeader(t *testing.T, value []byte) header {
	t.Helper()
	var h header
	if err := json.Unmarshal(value, &h); err != nil {
		t.Errorf("message value %s: %v", value, err)
	}
	return h
}

func byEventID(evs []event) map[string]event {
	m := make(map[string]event, len(evs))
	for _, e := range evs {
		m[e.eventID] = e
	}
	return m
}

// Spec 012 R6 (a) to (e): one leader publishes in id order with the booking
// ID as key, marks rows only after the broker acknowledged them, polls again
// at once after a full batch, backs off 1, 2, 4 ... 30 s on failure (reset by
// a success) while counting publish_attempts, and gives up leadership when
// its connection fails.
func TestRelay_R6_PublishesInOrderAndMarksAfterAck(t *testing.T) {
	f := newFixture(t)
	cluster := newCluster(t)
	topic := "r6-" + uniq()
	logger, logs := newLogger()
	kp := newPublisher(t, cluster.ListenAddrs(), topic, logger)

	evs := f.addEvents(events.TypeConfirmed, f.sqlBookings(250)...)
	own := byEventID(evs)

	var mu sync.Mutex
	var trace []string
	calls := 0
	failOn := map[int]bool{1: true, 2: true, 3: true, 4: true, 5: true, 6: true, 7: true, 9: true}
	failedIn := map[string]int{} // eventId -> failed calls that carried it
	var sent []string            // own eventIds in the order of acknowledged calls
	pub := funcPublisher{
		ensure: kp.EnsureTopic,
		publish: func(ctx context.Context, msgs []Message) error {
			if len(msgs) > RelayBatchSize {
				t.Errorf("batch of %d messages, more than %d", len(msgs), RelayBatchSize)
			}
			var mine []event
			for _, m := range msgs {
				h := decodeHeader(t, m.Value)
				if e, ok := own[h.EventID]; ok {
					mine = append(mine, e)
					if m.Key != strconv.FormatInt(e.bookingID, 10) {
						t.Errorf("event %d: key %q, want booking %d", e.id, m.Key, e.bookingID)
					}
					if h.Type != events.TypeConfirmed || h.Version != 1 {
						t.Errorf("event %d: header %+v", e.id, h)
					}
				}
			}
			// Nothing in the batch is marked before the broker answers.
			if n := len(mine) - f.unpublished(mine); n != 0 {
				t.Errorf("%d events of a batch were marked published before it was sent", n)
			}
			mu.Lock()
			calls++
			fail := failOn[calls]
			mu.Unlock()
			err := errInjected
			if !fail {
				err = kp.Publish(ctx, msgs)
			}
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				trace = append(trace, "fail")
				for _, e := range mine {
					failedIn[e.eventID]++
				}
				return err
			}
			trace = append(trace, "ok "+strconv.Itoa(len(msgs)))
			for _, e := range mine {
				sent = append(sent, e.eventID)
			}
			return nil
		},
	}
	key := "outbox:relay:test:" + f.tag
	r := &Relay{Pool: f.pool, Publisher: pub, LockKey: key, Logger: logger}
	// Every wait is recorded and returns at once, so the back-offs show up
	// in the trace without the test waiting for them.
	r.after = func(d time.Duration) <-chan time.Time {
		mu.Lock()
		trace = append(trace, "wait "+d.String())
		mu.Unlock()
		return time.After(time.Millisecond)
	}
	startRelay(t, r)
	f.waitPublished(evs, 30*time.Second)

	mu.Lock()
	gotTrace := slices.Clone(trace)
	gotSent := slices.Clone(sent)
	wantFailed := make(map[string]int, len(failedIn))
	for k, v := range failedIn {
		wantFailed[k] = v
	}
	mu.Unlock()

	// (b) every own event acknowledged once, in id order.
	want := make([]string, len(evs))
	for i, e := range evs {
		want[i] = e.eventID
	}
	if !slices.Equal(gotSent, want) {
		t.Errorf("acknowledged order differs from id order (%d sent, %d own)", len(gotSent), len(evs))
	}

	// (c) and (d): what follows each publish.
	var backoffs []string
	for i, step := range gotTrace {
		if i+1 >= len(gotTrace) {
			break
		}
		next := gotTrace[i+1]
		switch {
		case step == "fail":
			backoffs = append(backoffs, strings.TrimPrefix(next, "wait "))
		case step == "ok "+strconv.Itoa(RelayBatchSize):
			if strings.HasPrefix(next, "wait") {
				t.Errorf("a full batch was followed by %q, want an immediate poll", next)
			}
		case strings.HasPrefix(step, "ok "):
			if next != "wait "+RelayPollInterval.String() {
				t.Errorf("a partial batch was followed by %q, want wait %s", next, RelayPollInterval)
			}
		}
	}
	if want := []string{"1s", "2s", "4s", "8s", "16s", "30s", "30s", "1s"}; !slices.Equal(backoffs, want) {
		t.Errorf("back-offs %v, want %v", backoffs, want)
	}

	// (d) publish_attempts counts the failed calls each row was in.
	rows, err := f.pool.Query(context.Background(),
		`SELECT event_id::text, publish_attempts FROM outbox_events WHERE id = ANY($1)`, ids(evs))
	f.must(err)
	attempts := 0
	for rows.Next() {
		var id string
		var n int
		f.must(rows.Scan(&id, &n))
		if n != wantFailed[id] {
			t.Errorf("event %s: publish_attempts %d, want %d", id, n, wantFailed[id])
		}
		attempts += n
	}
	f.must(rows.Err())
	if attempts == 0 {
		t.Error("no own event was in a failed batch")
	}

	// The topic holds every own event once, keyed by booking, in id order
	// within each partition.
	recs := readTopic(t, cluster.ListenAddrs(), topic, 10*time.Second, func(recs []*kgo.Record) bool {
		n := 0
		for _, r := range recs {
			if _, ok := own[decodeHeader(t, r.Value).EventID]; ok {
				n++
			}
		}
		return n >= len(evs)
	})
	last := map[int32]int64{}
	for _, rec := range recs {
		e, ok := own[decodeHeader(t, rec.Value).EventID]
		if !ok {
			continue
		}
		if string(rec.Key) != strconv.FormatInt(e.bookingID, 10) {
			t.Errorf("record key %q, want %d", rec.Key, e.bookingID)
		}
		if e.id <= last[rec.Partition] {
			t.Errorf("partition %d: event %d after %d", rec.Partition, e.id, last[rec.Partition])
		}
		last[rec.Partition] = e.id
	}

	// (e) a failed leader connection ends leadership; the relay takes the
	// lock again on a new connection and keeps publishing.
	holders := f.lockHolders(key)
	if len(holders) != 1 {
		t.Fatalf("lock holders %v, want one", holders)
	}
	_, err = f.pool.Exec(context.Background(), `SELECT pg_terminate_backend($1)`, holders[0])
	f.must(err)
	more := f.addEvents(events.TypeConfirmed, f.sqlBookings(1)...)
	f.waitPublished(more, 10*time.Second)
	if !strings.Contains(logs.String(), "outbox relay lost its leader connection") {
		t.Error("no log line for the lost leader connection")
	}
	if now := f.lockHolders(key); len(now) != 1 || now[0] == holders[0] {
		t.Errorf("lock holders after the failure %v, want one new backend (old %d)", now, holders[0])
	}
}

// Spec 012 R6 and R17: while Publish waits for the broker, the relay holds
// no row lock and no open transaction.
func TestRelay_R6_NoTransactionWhilePublishing(t *testing.T) {
	f := newFixture(t)
	cluster := newCluster(t)
	logger, _ := newLogger()
	kp := newPublisher(t, cluster.ListenAddrs(), "r6tx-"+uniq(), logger)
	evs := f.addEvents(events.TypeConfirmed, f.sqlBookings(3)...)
	own := byEventID(evs)

	blocked := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	pub := funcPublisher{ensure: kp.EnsureTopic, publish: func(ctx context.Context, msgs []Message) error {
		for _, m := range msgs {
			if _, ok := own[decodeHeader(t, m.Value).EventID]; ok {
				once.Do(func() {
					close(blocked)
					<-release
				})
				break
			}
		}
		return kp.Publish(ctx, msgs)
	}}
	key := "outbox:relay:test:" + f.tag
	startRelay(t, &Relay{Pool: f.pool, Publisher: pub, LockKey: key, Logger: logger})
	select {
	case <-blocked:
	case <-time.After(10 * time.Second):
		t.Fatal("the relay never published the test's events")
	}

	ctx := context.Background()
	tx, err := f.pool.Begin(ctx)
	f.must(err)
	_, err = tx.Exec(ctx, `SELECT id FROM outbox_events WHERE id = ANY($1) FOR UPDATE NOWAIT`, ids(evs))
	_ = tx.Rollback(ctx)
	if err != nil {
		t.Errorf("locking the batch rows while Publish waits: %v", err)
	}
	holders := f.lockHolders(key)
	if len(holders) != 1 {
		t.Fatalf("lock holders %v, want one", holders)
	}
	var state string
	f.must(f.pool.QueryRow(ctx, `SELECT state FROM pg_stat_activity WHERE pid = $1`, holders[0]).Scan(&state))
	if state != "idle" {
		t.Errorf("leader connection is %q while Publish waits, want idle", state)
	}
	close(release)
	f.waitPublished(evs, 10*time.Second)
}

// Spec 012 R7: of three relays on one database, one publishes at a time; when
// the leader is stopped, or its connection is killed, another takes over and
// publishes a new event within 10 seconds, and no pooled connection keeps the
// lock.
func TestRelay_R7_SingleLeaderAndFailover(t *testing.T) {
	f := newFixture(t)
	cluster := newCluster(t)
	logger, _ := newLogger()
	kp := newPublisher(t, cluster.ListenAddrs(), "r7-"+uniq(), logger)
	key := "outbox:relay:test:" + f.tag

	var inFlight atomic.Int32
	var mu sync.Mutex
	who := map[string]int{} // eventId -> relay that published it
	stops := make([]func(), 3)
	for i := range stops {
		pub := funcPublisher{ensure: kp.EnsureTopic, publish: func(ctx context.Context, msgs []Message) error {
			if inFlight.Add(1) > 1 {
				t.Error("two relays were publishing at the same time")
			}
			defer inFlight.Add(-1)
			if err := kp.Publish(ctx, msgs); err != nil {
				return err
			}
			mu.Lock()
			defer mu.Unlock()
			for _, m := range msgs {
				who[decodeHeader(t, m.Value).EventID] = i
			}
			return nil
		}}
		stops[i] = startRelay(t, &Relay{Pool: f.pool, Publisher: pub, LockKey: key, Logger: logger})
	}
	publishedBy := func(e event) int {
		mu.Lock()
		defer mu.Unlock()
		return who[e.eventID]
	}

	first := f.addEvents(events.TypeConfirmed, f.sqlBookings(1)...)
	f.waitPublished(first, 10*time.Second)
	leader := publishedBy(first[0])

	// The leader's context is cancelled.
	stops[leader]()
	second := f.addEvents(events.TypeConfirmed, f.sqlBookings(1)...)
	took := f.waitPublished(second, 10*time.Second)
	next := publishedBy(second[0])
	if next == leader {
		t.Errorf("relay %d published after it was stopped", leader)
	}
	t.Logf("after stopping relay %d, relay %d published in %s", leader, next, took)
	holders := f.lockHolders(key)
	if len(holders) != 1 {
		t.Fatalf("lock holders after the stop %v, want only the new leader", holders)
	}

	// The new leader's connection is killed.
	_, err := f.pool.Exec(context.Background(), `SELECT pg_terminate_backend($1)`, holders[0])
	f.must(err)
	third := f.addEvents(events.TypeConfirmed, f.sqlBookings(1)...)
	took = f.waitPublished(third, 10*time.Second)
	t.Logf("after killing relay %d's connection, relay %d published in %s", next, publishedBy(third[0]), took)
	if now := f.lockHolders(key); len(now) != 1 || now[0] == holders[0] {
		t.Errorf("lock holders after the kill %v, want one new backend (killed %d)", now, holders[0])
	}
}

// Spec 012 R7: a booking's first booking.confirmed delivery reaches its
// partition before its first booking.cancelled delivery, even when a batch
// is retried after being produced.
func TestRelay_R7_ConfirmedBeforeCancelledPerBooking(t *testing.T) {
	f := newFixture(t)
	cluster := newCluster(t)
	topic := "r7order-" + uniq()
	logger, _ := newLogger()
	kp := newPublisher(t, cluster.ListenAddrs(), topic, logger)

	bookings := f.sqlBookings(30)
	evs := append(f.addEvents(events.TypeConfirmed, bookings...), f.addEvents(events.TypeCancelled, bookings...)...)
	own := byEventID(evs)

	var ownCalls atomic.Int32
	pub := funcPublisher{ensure: kp.EnsureTopic, publish: func(ctx context.Context, msgs []Message) error {
		if err := kp.Publish(ctx, msgs); err != nil {
			return err
		}
		for _, m := range msgs {
			if _, ok := own[decodeHeader(t, m.Value).EventID]; ok {
				if ownCalls.Add(1) == 2 {
					return errInjected // produced, but reported as failed: retried whole
				}
				break
			}
		}
		return nil
	}}
	r := &Relay{Pool: f.pool, Publisher: pub, LockKey: "outbox:relay:test:" + f.tag, BatchSize: 7, Logger: logger}
	startRelay(t, r)
	f.waitPublished(evs, 30*time.Second)

	recs := readTopic(t, cluster.ListenAddrs(), topic, 10*time.Second, func(recs []*kgo.Record) bool {
		seen := map[string]bool{}
		for _, r := range recs {
			if _, ok := own[decodeHeader(t, r.Value).EventID]; ok {
				seen[decodeHeader(t, r.Value).EventID] = true
			}
		}
		return len(seen) == len(evs)
	})
	type firsts struct{ confirmed, cancelled int }
	pos := map[int64]*firsts{}
	partition := map[int64]int32{}
	dups := 0
	count := map[string]int{}
	for i, rec := range recs { // records of one partition arrive in offset order
		e, ok := own[decodeHeader(t, rec.Value).EventID]
		if !ok {
			continue
		}
		if count[e.eventID]++; count[e.eventID] > 1 {
			dups++
		}
		if p, ok := partition[e.bookingID]; ok && p != rec.Partition {
			t.Errorf("booking %d's events are on partitions %d and %d", e.bookingID, p, rec.Partition)
		}
		partition[e.bookingID] = rec.Partition
		fs := pos[e.bookingID]
		if fs == nil {
			fs = &firsts{-1, -1}
			pos[e.bookingID] = fs
		}
		if e.typ == events.TypeConfirmed && fs.confirmed < 0 {
			fs.confirmed = i
		}
		if e.typ == events.TypeCancelled && fs.cancelled < 0 {
			fs.cancelled = i
		}
	}
	for b, fs := range pos {
		if fs.confirmed < 0 || fs.cancelled < 0 || fs.confirmed > fs.cancelled {
			t.Errorf("booking %d: first confirmed at %d, first cancelled at %d", b, fs.confirmed, fs.cancelled)
		}
	}
	if dups == 0 {
		t.Error("the retried batch produced no duplicates; the test didn't exercise a retry")
	}
}

// Spec 012 R8: with the broker down, booking and cancelling work as in spec
// 010 and /readyz answers 200; the events wait in the outbox and are all
// published within 35 seconds of the broker coming back.
func TestRelay_R8_BrokerDownBookingsUnaffected(t *testing.T) {
	f := newFixture(t)
	topic := "r8-" + uniq()
	// The broker keeps its data on disk, like Redpanda's volume, so the topic
	// (and its ID) survives the restart.
	dir := t.TempDir()
	first, err := kfake.NewCluster(kfake.NumBrokers(1), kfake.DataDir(dir))
	f.must(err)
	addrs := first.ListenAddrs()
	_, portText, err := net.SplitHostPort(addrs[0])
	f.must(err)
	port, err := strconv.Atoi(portText)
	f.must(err)
	logger, logs := newLogger()
	t.Cleanup(func() {
		if t.Failed() {
			t.Log(logs.String())
		}
	})
	kp := newPublisher(t, addrs, topic, logger)
	startRelay(t, &Relay{Pool: f.pool, Publisher: kp, LockKey: "outbox:relay:test:" + f.tag, Logger: logger})

	warm := f.realBooking(0, false)
	f.waitPublished(f.eventsOf(warm.ID), 10*time.Second)

	first.Close()
	b := f.realBooking(2, true) // fails the test unless confirmed, then cancelled
	rec := httptest.NewRecorder()
	httpapi.NewRouter(httpapi.Deps{Logger: logger, DB: f.pool}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusOK {
		t.Errorf("/readyz with the broker down: %d, want 200", rec.Code)
	}
	evs := f.eventsOf(b.ID)
	if len(evs) != 2 {
		t.Fatalf("booking %d has %d events, want 2", b.ID, len(evs))
	}
	time.Sleep(3 * time.Second)
	if n := f.unpublished(evs); n != 2 {
		t.Fatalf("%d of 2 events unpublished with the broker down, want 2", n)
	}

	second := newCluster(t, kfake.Ports(port), kfake.DataDir(dir))
	took := f.waitPublished(evs, 35*time.Second)
	t.Logf("published %s after the broker came back", took)
	own := byEventID(evs)
	readTopic(t, second.ListenAddrs(), topic, 10*time.Second, func(recs []*kgo.Record) bool {
		seen := map[string]bool{}
		for _, r := range recs {
			if id := decodeHeader(t, r.Value).EventID; own[id].id != 0 {
				seen[id] = true
			}
		}
		return len(seen) == len(evs)
	})
}

// Spec 012 R9: a batch published but not marked is published again, with
// the same eventIds.
func TestRelay_R9_PublishedButNotMarkedIsRepublished(t *testing.T) {
	f := newFixture(t)
	cluster := newCluster(t)
	topic := "r9-" + uniq()
	logger, _ := newLogger()
	kp := newPublisher(t, cluster.ListenAddrs(), topic, logger)
	evs := f.addEvents(events.TypeConfirmed, f.sqlBookings(5)...)
	own := byEventID(evs)

	var failed atomic.Bool
	r := &Relay{Pool: f.pool, Publisher: kp, LockKey: "outbox:relay:test:" + f.tag, LeaderRetry: 100 * time.Millisecond, Logger: logger}
	r.beforeMark = func(batch []int64) error {
		if slices.Contains(batch, evs[0].id) && failed.CompareAndSwap(false, true) {
			return errInjected
		}
		return nil
	}
	startRelay(t, r)
	f.waitPublished(evs, 15*time.Second)
	if !failed.Load() {
		t.Fatal("the mark never failed")
	}

	recs := readTopic(t, cluster.ListenAddrs(), topic, 10*time.Second, func(recs []*kgo.Record) bool {
		n := map[string]int{}
		for _, r := range recs {
			n[decodeHeader(t, r.Value).EventID]++
		}
		for id := range own {
			if n[id] < 2 {
				return false
			}
		}
		return true
	})
	n := map[string]int{}
	for _, r := range recs {
		n[decodeHeader(t, r.Value).EventID]++
	}
	for id := range own {
		if n[id] != 2 {
			t.Errorf("event %s delivered %d times, want 2", id, n[id])
		}
	}
}

// Spec 012 R14: the relay creates the topic as specified, uses an existing
// one as it is (warning about its partition count), and publishes nothing
// when the topic can't be created.
func TestRelay_R14_EnsuresTopic(t *testing.T) {
	t.Run("creates a missing topic", func(t *testing.T) {
		f := newFixture(t)
		cluster := newCluster(t)
		topic := "r14-" + uniq()
		logger, _ := newLogger()
		startRelay(t, &Relay{Pool: f.pool, Publisher: newPublisher(t, cluster.ListenAddrs(), topic, logger),
			LockKey: "outbox:relay:test:" + f.tag, Logger: logger})
		f.waitPublished(f.addEvents(events.TypeConfirmed, f.sqlBookings(1)...), 10*time.Second)

		admin := adminClient(t, cluster)
		topics, err := admin.ListTopics(context.Background(), topic)
		f.must(err)
		d := topics[topic]
		if d.Err != nil || len(d.Partitions) != TopicPartitions {
			t.Fatalf("topic %+v, want %d partitions", d, TopicPartitions)
		}
		for _, p := range d.Partitions {
			if len(p.Replicas) != TopicReplicationFactor {
				t.Errorf("partition %d has %d replicas, want %d", p.Partition, len(p.Replicas), TopicReplicationFactor)
			}
		}
		cfgs, err := admin.DescribeTopicConfigs(context.Background(), topic)
		f.must(err)
		rc, err := cfgs.On(topic, nil)
		f.must(err)
		got := map[string]string{}
		for _, c := range rc.Configs {
			if c.Value != nil {
				got[c.Key] = *c.Value
			}
		}
		if got["retention.ms"] != "604800000" || got["cleanup.policy"] != "delete" {
			t.Errorf("topic configs retention.ms=%q cleanup.policy=%q", got["retention.ms"], got["cleanup.policy"])
		}
	})

	t.Run("uses an existing topic with one partition", func(t *testing.T) {
		f := newFixture(t)
		topic := "r14-" + uniq()
		cluster := newCluster(t, kfake.SeedTopics(1, topic))
		logger, logs := newLogger()
		startRelay(t, &Relay{Pool: f.pool, Publisher: newPublisher(t, cluster.ListenAddrs(), topic, logger),
			LockKey: "outbox:relay:test:" + f.tag, Logger: logger})
		f.waitPublished(f.addEvents(events.TypeConfirmed, f.sqlBookings(1)...), 10*time.Second)
		if n := strings.Count(logs.String(), `"msg":"outbox topic has an unexpected partition count"`); n != 1 {
			t.Errorf("%d partition-count warnings, want 1", n)
		}
		if strings.Contains(logs.String(), "outbox topic created") {
			t.Error("the existing topic was created again")
		}
	})

	t.Run("a failing CreateTopics publishes nothing", func(t *testing.T) {
		f := newFixture(t)
		cluster := newCluster(t)
		cluster.ControlKey(int16(kmsg.CreateTopics), func(kreq kmsg.Request) (kmsg.Response, error, bool) {
			cluster.KeepControl()
			req := kreq.(*kmsg.CreateTopicsRequest)
			resp := req.ResponseKind().(*kmsg.CreateTopicsResponse)
			for _, rt := range req.Topics {
				st := kmsg.NewCreateTopicsResponseTopic()
				st.Topic = rt.Topic
				st.ErrorCode = kerr.PolicyViolation.Code
				resp.Topics = append(resp.Topics, st)
			}
			return resp, nil, true
		})
		topic := "r14-" + uniq()
		logger, logs := newLogger()
		kp := newPublisher(t, cluster.ListenAddrs(), topic, logger)
		var publishes atomic.Int32
		pub := funcPublisher{ensure: kp.EnsureTopic, publish: func(ctx context.Context, msgs []Message) error {
			publishes.Add(1)
			return kp.Publish(ctx, msgs)
		}}
		evs := f.addEvents(events.TypeConfirmed, f.sqlBookings(1)...)
		startRelay(t, &Relay{Pool: f.pool, Publisher: pub, LockKey: "outbox:relay:test:" + f.tag, Logger: logger})
		time.Sleep(4 * time.Second) // first try, then back-offs of 1 and 2 s

		if n := publishes.Load(); n != 0 {
			t.Errorf("Publish called %d times without a topic", n)
		}
		if f.unpublished(evs) != 1 {
			t.Error("the event was marked published without a topic")
		}
		var attempts int
		f.must(f.pool.QueryRow(context.Background(), `SELECT publish_attempts FROM outbox_events WHERE id = $1`, evs[0].id).Scan(&attempts))
		if attempts < 2 {
			t.Errorf("publish_attempts %d, want at least 2 failed passes", attempts)
		}
		if !strings.Contains(logs.String(), "outbox publish failed") {
			t.Error("no log line for the failed topic check")
		}
		topics, err := adminClient(t, cluster).ListTopics(context.Background(), topic)
		f.must(err)
		if topics.Has(topic) && topics[topic].Err == nil {
			t.Error("the topic exists")
		}
	})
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

// Spec 012 R15: cleanup deletes published rows older than 7 days, 1,000 per
// statement, and never an unpublished or recent row; the leader runs it at
// leadership and then on its interval.
func TestRelay_R15_CleanupDeletesOnlyOldPublished(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	bookings := f.sqlBookings(1252)
	old, unpublished, recent := bookings[:1250], bookings[1250], bookings[1251]
	_, err := f.pool.Exec(ctx, `
		INSERT INTO outbox_events (event_type, booking_id, payload, created_at, published_at)
		SELECT t, b, '{}', now() - interval '9 days', now() - interval '8 days'
		FROM unnest($1::bigint[]) b, unnest(ARRAY['booking.confirmed', 'booking.cancelled']) t`, old)
	f.must(err)
	_, err = f.pool.Exec(ctx, `INSERT INTO outbox_events (event_type, booking_id, payload, created_at)
		VALUES ('booking.confirmed', $1, '{}', now() - interval '30 days')`, unpublished)
	f.must(err)
	_, err = f.pool.Exec(ctx, `INSERT INTO outbox_events (event_type, booking_id, payload, created_at, published_at)
		VALUES ('booking.confirmed', $1, '{}', now() - interval '3 days', now() - interval '2 days')`, recent)
	f.must(err)
	count := func(b []int64) int {
		var n int
		f.must(f.pool.QueryRow(ctx, `SELECT count(*) FROM outbox_events WHERE booking_id = ANY($1)`, b).Scan(&n))
		return n
	}
	if n := count(old); n != 2500 {
		t.Fatalf("%d old published rows, want 2500", n)
	}

	logger, _ := newLogger()
	r := &Relay{Pool: f.pool, Logger: logger}
	r.defaults()
	c, err := f.pool.Acquire(ctx)
	f.must(err)
	statements, err := r.cleanup(ctx, c)
	c.Release()
	f.must(err)
	if statements != 3 {
		t.Errorf("cleanup ran %d statements, want 3 (1,000 + 1,000 + 500)", statements)
	}
	if n := count(old); n != 0 {
		t.Errorf("%d old published rows left", n)
	}
	if count([]int64{unpublished}) != 1 || count([]int64{recent}) != 1 {
		t.Error("cleanup deleted an unpublished or recently published row")
	}

	// A leader cleans up when it starts and then on its interval.
	cluster := newCluster(t)
	r = &Relay{Pool: f.pool, Publisher: newPublisher(t, cluster.ListenAddrs(), "r15-"+uniq(), logger),
		LockKey: "outbox:relay:test:" + f.tag, Logger: logger, cleanupInterval: 200 * time.Millisecond}
	startRelay(t, r)
	more := f.sqlBookings(1)
	_, err = f.pool.Exec(ctx, `INSERT INTO outbox_events (event_type, booking_id, payload, created_at, published_at)
		VALUES ('booking.confirmed', $1, '{}', now() - interval '9 days', now() - interval '8 days')`, more[0])
	f.must(err)
	deadline := time.Now().Add(5 * time.Second)
	for count(more) != 0 {
		if time.Now().After(deadline) {
			t.Fatal("the running leader did not clean up an old row within 5 s")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if count([]int64{unpublished}) != 1 {
		t.Error("the running leader deleted or kept back the unpublished row")
	}
}

// Spec 012 R20: the message value the relay sends validates against the
// schema and carries no secret or personal value of the booking.
func TestRelay_R20_MessageValueHasOnlyAllowedFields(t *testing.T) {
	f := newFixture(t)
	cluster := newCluster(t)
	logger, _ := newLogger()
	kp := newPublisher(t, cluster.ListenAddrs(), "r20-"+uniq(), logger)
	b := f.realBooking(4, true) // refundable: the cancel carries a refund
	evs := f.eventsOf(b.ID)
	if len(evs) != 2 {
		t.Fatalf("booking %d has %d events, want 2", b.ID, len(evs))
	}
	own := byEventID(evs)

	var mu sync.Mutex
	values := map[string][]byte{}
	pub := funcPublisher{ensure: kp.EnsureTopic, publish: func(ctx context.Context, msgs []Message) error {
		mu.Lock()
		for _, m := range msgs {
			if id := decodeHeader(t, m.Value).EventID; own[id].id != 0 {
				values[id] = m.Value
			}
		}
		mu.Unlock()
		return kp.Publish(ctx, msgs)
	}}
	startRelay(t, &Relay{Pool: f.pool, Publisher: pub, LockKey: "outbox:relay:test:" + f.tag, Logger: logger})
	f.waitPublished(evs, 10*time.Second)

	var forbidden []string
	var paymentKey, chargeRef, refundRef, bookingKey, holdKey, method, hash string
	f.must(f.pool.QueryRow(context.Background(), `
		SELECT b.payment_key::text, b.charge_ref, coalesce(b.refund_ref, ''), b.idempotency_key, h.idempotency_key,
		       b.payment_method, u.password_hash
		FROM bookings b JOIN holds h ON h.id = b.hold_id JOIN users u ON u.id = b.user_id
		WHERE b.id = $1`, b.ID).Scan(&paymentKey, &chargeRef, &refundRef, &bookingKey, &holdKey, &method, &hash))
	for _, v := range []string{f.email, paymentKey, chargeRef, refundRef, bookingKey, holdKey, method, hash} {
		if v != "" {
			forbidden = append(forbidden, v)
		}
	}
	if refundRef == "" {
		t.Error("the cancelled booking has no refund_ref, so the test checks less than it should")
	}

	mu.Lock()
	defer mu.Unlock()
	for _, e := range evs {
		v, ok := values[e.eventID]
		if !ok {
			t.Errorf("event %d (%s) was not sent", e.id, e.typ)
			continue
		}
		if err := events.Validate(v); err != nil {
			t.Errorf("event %d (%s) fails the schema: %v", e.id, e.typ, err)
		}
		for _, s := range forbidden {
			if strings.Contains(string(v), s) {
				t.Errorf("event %d (%s) contains a forbidden value", e.id, e.typ)
			}
		}
	}
}

// Spec 014 R8, R9: the relay sends a row's traceparent as it is in a header,
// and no header for a row without one.
func TestRelay_R8_TraceparentHeader(t *testing.T) {
	f := newFixture(t)
	topic := "t8-" + uniq()
	cluster := newCluster(t, kfake.SeedTopics(1, topic))
	logger, _ := newLogger()
	evs := f.addEvents(events.TypeConfirmed, f.sqlBookings(3)...)
	want := map[string][]string{ // by booking, the message key
		formatID(evs[0].bookingID): nil,
		formatID(evs[1].bookingID): {"00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01"},
		formatID(evs[2].bookingID): {"not a traceparent"},
	}
	for _, e := range evs[1:] {
		_, err := f.pool.Exec(context.Background(), `UPDATE outbox_events SET traceparent = $2 WHERE id = $1`,
			e.id, want[formatID(e.bookingID)][0])
		f.must(err)
	}
	startRelay(t, &Relay{Pool: f.pool, Publisher: newPublisher(t, cluster.ListenAddrs(), topic, logger),
		LockKey: "outbox:relay:test:" + f.tag, Logger: logger})
	f.waitPublished(evs, 15*time.Second)
	got := map[string][]string{}
	readTopic(t, cluster.ListenAddrs(), topic, 15*time.Second, func(recs []*kgo.Record) bool {
		for _, r := range recs {
			if _, own := want[string(r.Key)]; !own {
				continue
			}
			var values []string
			for _, h := range r.Headers {
				if h.Key != "traceparent" {
					t.Errorf("unexpected header %s", h.Key)
				}
				values = append(values, string(h.Value))
			}
			got[string(r.Key)] = values
		}
		return len(got) == len(want)
	})
	for key, values := range want {
		if !slices.Equal(got[key], values) {
			t.Errorf("booking %s: traceparent headers %q, want %q", key, got[key], values)
		}
	}
}
