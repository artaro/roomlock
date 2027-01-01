// Package telemetry holds the metrics of the API and the worker (spec 014
// section 6.1), and their request IDs, spans and log fields (6.2).
// Every function takes the registry or tracer provider to use, so each process
// and each test has its own.
package telemetry

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// Results of a search's cache lookup.
const (
	LookupHit    = "hit"
	LookupMiss   = "miss"
	LookupError  = "error"
	LookupBypass = "bypass" // a city that spec 013 R2 doesn't cache
)

// Results of an event in the worker.
const (
	EventApplied   = "applied"
	EventDuplicate = "duplicate"
	EventSkipped   = "skipped"
	EventFailed    = "failed" // one attempt; the event is tried again
)

// Background tasks of the API.
const (
	TaskHoldExpiry        = "hold-expiry"
	TaskBookingReconciler = "booking-reconciler"
)

// queryTimeout limits a query during a scrape, so that stays under R5's 3 seconds.
const queryTimeout = 2 * time.Second

// Serve opens the metrics port and answers GET /metrics from reg on it, and
// GET /healthz when healthz isn't nil (R1, R6). It returns once the port is
// open; stop closes it.
func Serve(port string, reg *prometheus.Registry, healthz http.Handler, logger *slog.Logger) (stop func(), err error) {
	ln, err := net.Listen("tcp", ":"+port) //nolint:gosec // G102: Prometheus connects from another pod
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", promhttp.HandlerFor(reg, promhttp.HandlerOpts{}))
	if healthz != nil {
		mux.Handle("GET /healthz", healthz)
	}
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
			logger.Error("metrics server stopped", "err", err)
		}
	}()
	logger.Info("metrics listening", "addr", ln.Addr().String())
	return func() { _ = srv.Close() }, nil
}

// HTTPRequests returns the middleware that gives each request its ID and span
// (R7), and counts it once when it is finished (R2). It goes around the request
// logger, which logs the ID, and the recoverer, so that a panic counts as 500.
func HTTPRequests(reg prometheus.Registerer, tp trace.TracerProvider) func(http.Handler) http.Handler {
	tracer := tp.Tracer(tracerName)
	duration := promauto.With(reg).NewHistogramVec(prometheus.HistogramOpts{
		Name:    "roomlock_http_request_duration_seconds",
		Help:    "Time to answer an HTTP request, by method, route and status code.",
		Buckets: append([]float64{0.001}, prometheus.DefBuckets...),
	}, []string{"method", "route", "code"})
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/healthz" || r.URL.Path == "/readyz" {
				// An ID for its log lines, but no trace: rootSampler drops this kind (R11).
				ctx, span := tracer.Start(r.Context(), "health check", trace.WithSpanKind(trace.SpanKindInternal))
				defer span.End()
				next.ServeHTTP(w, r.WithContext(ctx))
				return
			}
			start := time.Now()
			ctx, span := tracer.Start(withParent(r.Context(), r.Header.Values(header)), "request", trace.WithSpanKind(trace.SpanKindServer))
			defer span.End()
			r = r.WithContext(ctx)
			ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
			next.ServeHTTP(ww, r)
			method, route, code := methodLabel(r.Method), routeLabel(r), statusCode(ctx, ww.Status())
			duration.WithLabelValues(method, route, strconv.Itoa(code)).Observe(time.Since(start).Seconds())
			span.SetName(method + " " + route)
			span.SetAttributes(
				attribute.String("http.request.method", method),
				attribute.String("http.route", route),
				attribute.Int("http.response.status_code", code))
			if code >= 499 { // what R17 counts as failed
				span.SetStatus(codes.Error, "")
			}
		})
	}
}

// The three labels take few values whatever a caller sends (R3).

func methodLabel(method string) string {
	if method == http.MethodGet || method == http.MethodPost {
		return method
	}
	return "other"
}

// routeLabel asks the router for the pattern. The request's own RoutePattern
// isn't enough: when RequireAuth refuses a request, routing has stopped at
// "/holds/*".
func routeLabel(r *http.Request) string {
	path := r.URL.RawPath // what chi routes by
	if path == "" {
		path = r.URL.Path
	}
	route := chi.RouteContext(r.Context()).Routes.Find(chi.NewRouteContext(), r.Method, path)
	if route = strings.TrimSuffix(route, "/"); route == "" {
		return "unmatched"
	}
	return route
}

func statusCode(ctx context.Context, status int) int {
	switch {
	case errors.Is(ctx.Err(), context.Canceled): // nothing but the caller leaving cancels it before this
		status = 499
	case status == 0: // the handler wrote nothing, and net/http sends 200
		status = http.StatusOK
	}
	return status
}

// CacheLookups returns the function that counts one search by its result.
func CacheLookups(reg prometheus.Registerer) func(result string) {
	lookups := promauto.With(reg).NewCounterVec(prometheus.CounterOpts{
		Name: "roomlock_search_cache_lookups_total",
		Help: "Hotel searches, by what the search cache answered.",
	}, []string{"result"})
	for _, result := range []string{LookupHit, LookupMiss, LookupError, LookupBypass} {
		lookups.WithLabelValues(result) // shows 0 from the start (R4)
	}
	return func(result string) { lookups.WithLabelValues(result).Inc() }
}

// ConsumerEvents returns the function that counts one event, or one failed
// attempt, of one of the named consumers.
func ConsumerEvents(reg prometheus.Registerer, consumers ...string) func(consumer, result string) {
	events := promauto.With(reg).NewCounterVec(prometheus.CounterOpts{
		Name: "roomlock_consumer_events_total",
		Help: "Booking events handled by the worker, by consumer and result; failed counts attempts.",
	}, []string{"consumer", "result"})
	for _, consumer := range consumers {
		for _, result := range []string{EventApplied, EventDuplicate, EventSkipped, EventFailed} {
			events.WithLabelValues(consumer, result) // shows 0 from the start (R4)
		}
	}
	return func(consumer, result string) { events.WithLabelValues(consumer, result).Inc() }
}

// TaskSuccess returns the function that notes a task's sweep without an error.
// Starting counts as one, so a task that never works also goes stale.
func TaskSuccess(reg prometheus.Registerer) func(task string) {
	last := promauto.With(reg).NewGaugeVec(prometheus.GaugeOpts{
		Name: "roomlock_task_last_success_timestamp_seconds",
		Help: "When a background task last finished a sweep without an error, or started.",
	}, []string{"task"})
	succeeded := func(task string) { last.WithLabelValues(task).SetToCurrentTime() }
	succeeded(TaskHoldExpiry)
	succeeded(TaskBookingReconciler)
	return succeeded
}

type poolCollector struct{ pool *pgxpool.Pool }

var (
	poolConnections = prometheus.NewDesc("roomlock_db_pool_connections",
		"Connections in the Postgres pool, by state; max is the pool's limit.", []string{"state"}, nil)
	poolWaits = prometheus.NewDesc("roomlock_db_pool_waits_total",
		"Times a query had to wait for a connection to be free or opened.", nil, nil)
	poolWaitSeconds = prometheus.NewDesc("roomlock_db_pool_wait_seconds_total",
		"Time spent waiting for a connection.", nil, nil)
)

// RegisterPool reports pool's connections and waits.
func RegisterPool(reg prometheus.Registerer, pool *pgxpool.Pool) {
	reg.MustRegister(poolCollector{pool})
}

func (poolCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- poolConnections
	ch <- poolWaits
	ch <- poolWaitSeconds
}

func (c poolCollector) Collect(ch chan<- prometheus.Metric) {
	s := c.pool.Stat()
	ch <- prometheus.MustNewConstMetric(poolConnections, prometheus.GaugeValue, float64(s.AcquiredConns()), "acquired")
	ch <- prometheus.MustNewConstMetric(poolConnections, prometheus.GaugeValue, float64(s.IdleConns()), "idle")
	ch <- prometheus.MustNewConstMetric(poolConnections, prometheus.GaugeValue, float64(s.MaxConns()), "max")
	ch <- prometheus.MustNewConstMetric(poolWaits, prometheus.CounterValue, float64(s.EmptyAcquireCount()))
	ch <- prometheus.MustNewConstMetric(poolWaitSeconds, prometheus.CounterValue, s.EmptyAcquireWaitTime().Seconds())
}

// RowQuerier is the part of a pool that the outbox gauges need.
type RowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

type outboxCollector struct {
	db     RowQuerier
	logger *slog.Logger
}

var (
	outboxEvents = prometheus.NewDesc("roomlock_outbox_unpublished_events",
		"Booking events waiting to be published.", nil, nil)
	outboxAge = prometheus.NewDesc("roomlock_outbox_oldest_unpublished_age_seconds",
		"Age of the oldest event waiting to be published, or 0.", nil, nil)
)

// RegisterOutbox reports the events that wait in the outbox. It queries db on
// every scrape.
func RegisterOutbox(reg prometheus.Registerer, db RowQuerier, logger *slog.Logger) {
	reg.MustRegister(outboxCollector{db, logger})
}

func (outboxCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- outboxEvents
	ch <- outboxAge
}

func (c outboxCollector) Collect(ch chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()
	var count, age float64
	if err := c.db.QueryRow(ctx, `
		SELECT count(*), COALESCE(EXTRACT(epoch FROM clock_timestamp() - min(created_at)), 0)
		FROM outbox_events WHERE published_at IS NULL`).Scan(&count, &age); err != nil {
		// Sending the error to ch would turn the whole page into a 500 (R5).
		c.logger.Warn("outbox metrics left out", "err", err)
		return
	}
	ch <- prometheus.MustNewConstMetric(outboxEvents, prometheus.GaugeValue, count)
	ch <- prometheus.MustNewConstMetric(outboxAge, prometheus.GaugeValue, age)
}

type jobCollector struct {
	db     *pgxpool.Pool
	logger *slog.Logger
}

var jobLastSuccess = prometheus.NewDesc("roomlock_job_last_success_timestamp_seconds",
	"When a scheduled job last worked, or when its row was made.", []string{"name"}, nil)

// RegisterJobs reports when the scheduled jobs last worked (spec 017 R16). Each one
// writes that to job_runs itself, because it is gone before Prometheus could ask it.
// It queries db on every scrape.
func RegisterJobs(reg prometheus.Registerer, db *pgxpool.Pool, logger *slog.Logger) {
	reg.MustRegister(jobCollector{db, logger})
}

func (jobCollector) Describe(ch chan<- *prometheus.Desc) { ch <- jobLastSuccess }

func (c jobCollector) Collect(ch chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()
	rows, _ := c.db.Query(ctx, `SELECT job, EXTRACT(epoch FROM last_success_at)::float8 FROM job_runs`)
	type run struct {
		Job string
		At  float64
	}
	runs, err := pgx.CollectRows(rows, pgx.RowToStructByPos[run])
	if err != nil {
		// As in outboxCollector. The alerts fire when the metric stays away.
		c.logger.Warn("job metrics left out", "err", err)
		return
	}
	for _, r := range runs {
		ch <- prometheus.MustNewConstMetric(jobLastSuccess, prometheus.GaugeValue, r.At, r.Job)
	}
}
