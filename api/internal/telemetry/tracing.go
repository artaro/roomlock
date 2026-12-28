package telemetry

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/exaring/otelpgx"
	"github.com/jackc/pgx/v5"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

const (
	tracerName   = "github.com/artaro/roomlock/api/internal/telemetry"
	header       = "traceparent"
	flushTimeout = 2 * time.Second // R13
	warnInterval = time.Minute     // R13
)

// StartTracing returns the process's source of spans and request IDs, which
// sends spans to endpoint (OTEL_EXPORTER_OTLP_ENDPOINT). Without an endpoint it
// only makes IDs. Call flush last, once nothing makes spans any more: it sends
// what is left, for at most flushTimeout, even when its context is cancelled.
func StartTracing(service, endpoint string, logger *slog.Logger) (tp *sdktrace.TracerProvider, flush func(context.Context), err error) {
	if endpoint == "" {
		return sdktrace.NewTracerProvider(sdktrace.WithSampler(sdktrace.NeverSample())), func(context.Context) {}, nil
	}
	// New doesn't connect. No retries: they would keep the one sending
	// goroutine busy for up to a minute while new spans fill the queue.
	otlp, err := otlptracehttp.New(context.Background(),
		otlptracehttp.WithEndpointURL(endpoint+"/v1/traces"),
		otlptracehttp.WithRetry(otlptracehttp.RetryConfig{Enabled: false}))
	if err != nil {
		return nil, nil, err
	}
	exporter := &quietExporter{SpanExporter: otlp, logger: logger}
	tp = sdktrace.NewTracerProvider(
		sdktrace.WithResource(resource.NewSchemaless(attribute.String("service.name", service))),
		sdktrace.WithSampler(sdktrace.ParentBased(rootSampler{})),
		sdktrace.WithBatcher(exporter))
	return tp, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), flushTimeout)
		defer cancel()
		if err := tp.Shutdown(ctx); err != nil {
			exporter.warn(err)
		}
	}, nil
}

// rootSampler decides which spans start a trace (R11): a request or an event,
// never a query or a Redis call that a background task makes.
type rootSampler struct{}

func (rootSampler) ShouldSample(p sdktrace.SamplingParameters) sdktrace.SamplingResult {
	if p.Kind == trace.SpanKindServer || p.Kind == trace.SpanKindConsumer {
		return sdktrace.SamplingResult{Decision: sdktrace.RecordAndSample}
	}
	return sdktrace.SamplingResult{Decision: sdktrace.Drop}
}

func (rootSampler) Description() string { return "requests and events" }

// quietExporter logs a failure to send at most once a warnInterval and returns
// none, because the SDK prints each error it gets (R13).
type quietExporter struct {
	sdktrace.SpanExporter
	logger *slog.Logger

	mu     sync.Mutex
	warned time.Time
}

func (e *quietExporter) ExportSpans(ctx context.Context, spans []sdktrace.ReadOnlySpan) error {
	if err := e.SpanExporter.ExportSpans(ctx, spans); err != nil {
		e.warn(err)
	}
	return nil
}

func (e *quietExporter) warn(err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.warned.IsZero() && time.Since(e.warned) < warnInterval {
		return
	}
	e.warned = time.Now()
	e.logger.Warn("traces not sent", "err", err)
}

// PostgresTracer makes a span of each query that belongs to a trace. The span
// has the SQL with its $1 placeholders, never the values (R12).
func PostgresTracer(tp trace.TracerProvider) pgx.QueryTracer {
	return otelpgx.NewTracer(otelpgx.WithTracerProvider(tp), otelpgx.WithDisableConnectionDetailsInAttributes())
}

// withParent returns ctx with the span that the values of a traceparent header
// name, if there is one value and it is valid (R7, R9). A header that is sent
// twice or has another length is no better than a missing one.
func withParent(ctx context.Context, values []string) context.Context {
	if len(values) != 1 || len(values[0]) != len("00-0123456789abcdef0123456789abcdef-0123456789abcdef-01") {
		return ctx
	}
	return propagation.TraceContext{}.Extract(ctx, propagation.MapCarrier{header: values[0]})
}

// Traceparent returns the traceparent of the span that ctx is in, or "" without
// one, as in a background task.
func Traceparent(ctx context.Context) string {
	carrier := propagation.MapCarrier{}
	propagation.TraceContext{}.Inject(ctx, carrier)
	return carrier[header]
}

// StartEvent starts the span of one event in one consumer, under the span that
// the values of its traceparent header name, or in a new trace (R8, R9).
func StartEvent(ctx context.Context, tp trace.TracerProvider, consumer string, traceparent []string) (context.Context, trace.Span) {
	return tp.Tracer(tracerName).Start(withParent(ctx, traceparent), consumer+" consumer", trace.WithSpanKind(trace.SpanKindConsumer))
}

// LogHandler adds request_id to each line that is logged with a request's
// context: the request's trace ID (R7).
func LogHandler(h slog.Handler) slog.Handler { return logHandler{h} }

type logHandler struct{ slog.Handler }

func (h logHandler) Handle(ctx context.Context, rec slog.Record) error {
	if sc := trace.SpanContextFromContext(ctx); sc.HasTraceID() {
		rec.AddAttrs(slog.String("request_id", sc.TraceID().String()))
	}
	return h.Handler.Handle(ctx, rec)
}

func (h logHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return logHandler{h.Handler.WithAttrs(attrs)}
}

func (h logHandler) WithGroup(name string) slog.Handler { return logHandler{h.Handler.WithGroup(name)} }
