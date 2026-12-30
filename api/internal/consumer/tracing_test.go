package consumer

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/twmb/franz-go/pkg/kfake"
	"github.com/twmb/franz-go/pkg/kgo"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/artaro/roomlock/api/internal/booking"
	"github.com/artaro/roomlock/api/internal/hold"
	"github.com/artaro/roomlock/api/internal/payment"
	"github.com/artaro/roomlock/api/internal/telemetry"
	"github.com/artaro/roomlock/api/internal/telemetry/telemetrytest"
)

type eventLine struct {
	Msg, Consumer string
	RequestID     string `json:"request_id"`
	EventID       string `json:"event_id"`
}

func eventLines(t *testing.T, logs *logBuffer) []eventLine {
	t.Helper()
	var lines []eventLine
	for text := range strings.Lines(logs.String()) {
		var l eventLine
		if err := json.Unmarshal([]byte(text), &l); err != nil {
			t.Fatalf("log line %q: %v", text, err)
		}
		if l.Consumer != "" {
			lines = append(lines, l)
		}
	}
	return lines
}

// tracedPool is f's database, with spans of its queries.
func (f *fixture) tracedPool(tp trace.TracerProvider) *pgxpool.Pool {
	f.t.Helper()
	cfg := f.pool.Config()
	cfg.ConnConfig.Tracer = telemetry.PostgresTracer(tp)
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	f.must(err)
	f.t.Cleanup(pool.Close)
	return pool
}

// Spec 014 R8: a booking and its cancellation are followed from their requests
// through the outbox, the relay and Kafka to one span per consumer, whose log
// lines carry the request's ID. The relay itself adds no span (R11), and no
// span or line holds the guest's address (R12).
func TestTrace_R8_BookingReachesTheWorker(t *testing.T) {
	f := newFixture(t, fixtureOpts{exclusiveCatalog: true, relay: true}) // no other package's events reach its relay
	topic := "t8-" + uniq()
	cluster := newCluster(t, kfake.SeedTopics(1, topic))
	tempo := telemetrytest.NewReceiver(t)
	plain, logs := newLogger()
	logger := slog.New(telemetry.LogHandler(plain.Handler()))
	apiTracing, flushAPI, err := telemetry.StartTracing("api", tempo.URL, logger)
	f.must(err)
	workerTracing, flushWorker, err := telemetry.StartTracing("worker", tempo.URL, logger)
	f.must(err)

	stopRelay := startRelay(t, f.tracedPool(apiTracing), cluster.ListenAddrs(), topic, logger)
	var stops []func()
	var groups []string
	workerPool := f.tracedPool(workerTracing)
	for _, c := range []*Consumer{emailConsumer(), analyticsConsumer()} {
		c.Logger, c.Tracing, c.Pool = logger, workerTracing, workerPool
		groups = append(groups, "g-"+c.Name+"-"+uniq())
		stops = append(stops, f.startConsumer(c, cluster.ListenAddrs(), topic, groups[len(groups)-1]))
	}

	ctx, now := context.Background(), time.Now()
	apiPool := f.tracedPool(apiTracing)
	holds, svc := hold.NewRepository(apiPool), booking.NewService(apiPool, payment.NewFake(apiPool), booking.PaymentTimeout)
	user, email := f.user()
	// request runs fn as the API's middleware runs a handler.
	request := func(fn func(ctx context.Context)) trace.SpanContext {
		ctx, span := apiTracing.Tracer("test").Start(ctx, "request", trace.WithSpanKind(trace.SpanKindServer))
		defer span.End()
		fn(ctx)
		return span.SpanContext()
	}
	var id int64
	booked := request(func(ctx context.Context) {
		h, err := holds.CreateHold(ctx, hold.CreateInput{
			UserID: user, RoomTypeID: f.rt, CheckIn: day0, CheckOut: day0.AddDate(0, 0, 2), Guests: 1, IdempotencyKey: "hold-" + uniq(),
		}, now)
		f.must(err)
		res, err := svc.Book(ctx, booking.BookInput{
			UserID: user, HoldID: h.Hold.ID, PaymentMethod: "pm_card_ok", IdempotencyKey: "book-" + uniq(),
		}, now)
		f.must(err)
		id = res.Booking.ID
	})
	cancelled := request(func(ctx context.Context) {
		_, err := svc.Cancel(ctx, id, user, now)
		f.must(err)
	})
	ms := f.messages(id)
	if len(ms) != 2 {
		t.Fatalf("%d events, want 2", len(ms))
	}
	f.waitProcessed(NameEmail, eventIDs(ms), 15*time.Second)
	f.waitProcessed(NameAnalytics, eventIDs(ms), 15*time.Second)
	stopRelay()
	for _, stop := range stops {
		stop()
	}
	flushAPI(ctx)
	flushWorker(ctx)

	spans := tempo.Spans()
	for i, req := range []trace.SpanContext{booked, cancelled} {
		traceID := req.TraceID().String()
		for _, name := range []string{NameEmail, NameAnalytics} {
			var own []telemetrytest.Span
			for _, s := range spans {
				if s.TraceID == traceID && s.Name == name+" consumer" {
					own = append(own, s)
				}
			}
			if len(own) != 1 || own[0].Service != "worker" || own[0].ParentID != req.SpanID().String() || own[0].Failed {
				t.Fatalf("event %d: %s spans %+v, want one of the worker under the request", i, name, own)
			}
			queries := 0
			for _, s := range spans {
				if s.TraceID == traceID && s.ParentID == own[0].ID && s.Service == "worker" {
					queries++
				}
			}
			if queries == 0 {
				t.Errorf("event %d: no Postgres span under the %s consumer's", i, name)
			}
			found := 0
			for _, l := range eventLines(t, logs) {
				if l.Consumer == name && l.EventID == ms[i].eventID {
					found++
					if l.RequestID != traceID {
						t.Errorf("event %d: line %+v, want request_id %s", i, l, traceID)
					}
				}
			}
			if found != 1 {
				t.Errorf("event %d: %d lines of the %s consumer, want 1", i, found, name)
			}
		}
	}
	for _, s := range spans {
		if s.TraceID != booked.TraceID().String() && s.TraceID != cancelled.TraceID().String() {
			t.Errorf("span %q belongs to no request", s.Name)
		}
	}
	for name, text := range map[string]string{"spans": tempo.Raw(), "logs": logs.String()} {
		if strings.Contains(text, email) {
			t.Errorf("the %s contain the guest's address", name)
		}
	}
}

// Spec 014 R9: an event with no usable traceparent is processed as before,
// under a new request ID, and every line about it carries that ID, whether it
// is applied, a duplicate, skipped or tried again.
func TestConsumer_R9_EventWithoutTraceparent(t *testing.T) {
	const caller = "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01"
	header := func(values ...string) (hs []kgo.RecordHeader) {
		for _, v := range values {
			hs = append(hs, kgo.RecordHeader{Key: "traceparent", Value: []byte(v)})
		}
		return hs
	}
	f := newFixture(t, fixtureOpts{})
	topic := "t9-" + uniq()
	cluster := newCluster(t, kfake.SeedTopics(1, topic))
	ms := f.workload(3) // 5 events
	records := []*kgo.Record{
		{Value: ms[0].value},
		{Value: ms[0].value}, // a duplicate
		{Value: ms[1].value, Headers: header("not a traceparent")},
		{Value: ms[2].value, Headers: header("")},
		{Value: ms[3].value, Headers: header(caller, caller)},
		{Value: []byte("{"), Headers: header(strings.Replace(caller, "0af", "xyz", 1))}, // unreadable too
	}
	want := []struct{ msg, event string }{
		{"consumer failed to apply an event", ms[0].eventID},
		{"consumer applied an event", ms[0].eventID},
		{"consumer skipped a duplicate event", ms[0].eventID},
		{"consumer applied an event", ms[1].eventID},
		{"consumer applied an event", ms[2].eventID},
		{"consumer applied an event", ms[3].eventID},
		{"consumer skipped an unreadable message", ""},
	}
	cl, err := kgo.NewClient(kgo.SeedBrokers(cluster.ListenAddrs()...), kgo.DefaultProduceTopic(topic))
	f.must(err)
	f.must(cl.ProduceSync(context.Background(), records...).FirstErr())
	cl.Close()

	recorder := tracetest.NewSpanRecorder()
	plain, logs := newLogger()
	c := emailConsumer()
	c.Logger = slog.New(telemetry.LogHandler(plain.Handler()))
	c.Tracing = sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	c.after = func(time.Duration) <-chan time.Time { return time.After(time.Millisecond) }
	effect, failed := c.Effect, false
	c.Effect = func(ctx context.Context, tx pgx.Tx, ev Event) error {
		if !failed {
			failed = true
			return errors.New("injected")
		}
		return effect(ctx, tx, ev)
	}
	group := "g-" + uniq()
	stop := f.startConsumer(c, cluster.ListenAddrs(), topic, group)
	waitCaughtUp(t, cluster.ListenAddrs(), topic, 15*time.Second, group)
	stop()

	if n := f.processed(NameEmail, eventIDs(ms[:4])); n != 4 {
		t.Errorf("%d of 4 events applied", n)
	}
	spans, lines := recorder.Ended(), eventLines(t, logs)
	if len(spans) != len(records) || len(lines) != len(want) {
		t.Fatalf("%d spans and %d lines, want %d and %d: %+v", len(spans), len(lines), len(records), len(want), lines)
	}
	seen := map[string]bool{}
	for i, s := range spans {
		id := s.SpanContext().TraceID().String()
		if s.Parent().IsValid() || seen[id] || strings.Contains(caller, id) {
			t.Errorf("record %d: trace %s under %s, want a new one", i, id, s.Parent().SpanID())
		}
		seen[id] = true
	}
	spanOf := []int{0, 0, 1, 2, 3, 4, 5} // by line
	for i, l := range lines {
		id := spans[spanOf[i]].SpanContext().TraceID().String()
		if l.Msg != want[i].msg || l.EventID != want[i].event || l.RequestID != id {
			t.Errorf("line %d: %+v, want %+v with request_id %s", i, l, want[i], id)
		}
	}
}
