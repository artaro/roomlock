import {
  type Attributes,
  type Context,
  context,
  propagation,
  type SpanKind,
  trace,
} from "@opentelemetry/api";
import { AsyncLocalStorageContextManager } from "@opentelemetry/context-async-hooks";
import { W3CTraceContextPropagator } from "@opentelemetry/core";
import { OTLPTraceExporter } from "@opentelemetry/exporter-trace-otlp-http";
import { resourceFromAttributes } from "@opentelemetry/resources";
import {
  BatchSpanProcessor,
  ParentBasedSampler,
  type Sampler,
  SamplingDecision,
  TracerProvider,
} from "@opentelemetry/sdk-trace";

// Request IDs and spans of the web app (spec 014 R7, R8). Next.js makes the
// spans itself, through OpenTelemetry's globals that startTracing sets.

type Env = Record<string, string | undefined>;

/** The path that Kubernetes checks (deploy/base/web.yaml). It leaves no trace. */
export const PROBE_PATH = "/?probe";

const rootSampler: Sampler = {
  shouldSample(
    _context: Context,
    _traceId: string,
    _name: string,
    _kind: SpanKind,
    attributes: Attributes
  ) {
    return {
      decision:
        attributes["http.target"] === PROBE_PATH
          ? SamplingDecision.NOT_RECORD
          : SamplingDecision.RECORD_AND_SAMPLED,
    };
  },
  toString: () => "all but health checks",
};

/**
 * True for http:// or https://, a host and at most a port, the same rule as in
 * the API (R14, api/internal/config).
 */
function isEndpoint(value: string): boolean {
  const m =
    /^https?:\/\/(?:\[[\da-fA-F:.]+\]|[^\s/?#@:[\]\\]+)(?::(\d+))?$/.exec(
      value
    );
  if (!m || !URL.canParse(value)) return false;
  return m[1] === undefined || (/^[1-9]/.test(m[1]) && Number(m[1]) <= 65535);
}

/**
 * Gives every request an ID, and sends its spans to OTEL_EXPORTER_OTLP_ENDPOINT
 * when that is set. A malformed endpoint is one log line and no traces: the
 * site works without them. The line leaves the value out, because it may hold a
 * password.
 */
export function startTracing(
  env: Env = process.env,
  log: (line: Record<string, unknown>) => void = (line) =>
    console.error(JSON.stringify(line))
) {
  const endpoint = env.OTEL_EXPORTER_OTLP_ENDPOINT ?? "";
  const send = isEndpoint(endpoint);
  if (endpoint && !send)
    log({
      msg: "traces not sent",
      error:
        "OTEL_EXPORTER_OTLP_ENDPOINT must be http:// or https:// and a host, with no path, query or user",
    });
  context.setGlobalContextManager(
    new AsyncLocalStorageContextManager().enable()
  );
  propagation.setGlobalPropagator(new W3CTraceContextPropagator());
  const provider = new TracerProvider({
    resource: resourceFromAttributes({ "service.name": "web" }),
    sampler: new ParentBasedSampler({ root: rootSampler }),
    spanProcessors: send
      ? [
          new BatchSpanProcessor({
            exporter: new OTLPTraceExporter({ url: `${endpoint}/v1/traces` }),
            // Nothing flushes at exit, so spans may wait for less than the
            // 5 seconds between leaving the Service and SIGTERM (R13).
            scheduledDelayMillis: 1000,
          }),
        ]
      : [],
  });
  trace.setGlobalTracerProvider(provider);
  return provider;
}
