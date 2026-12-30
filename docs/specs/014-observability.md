# 014: Observability

| | |
| --- | --- |
| Status | Done |
| Depends on | 001, 002, 006, 007, 008, 009, 010, 011, 012, 013, 021 |
| Implementation PRs | [#165](https://github.com/artaro/roomlock/pull/165), [#166](https://github.com/artaro/roomlock/pull/166), [#170](https://github.com/artaro/roomlock/pull/170), [#171](https://github.com/artaro/roomlock/pull/171), [#172](https://github.com/artaro/roomlock/pull/172) |

## 1. Summary

**Goal:** see from one place whether Roomlock works, and follow one slow or failed request from the page to the database.

**Ships:**

- The API and the worker report metrics: requests, cache hits, database connections, waiting events, background tasks (R1 to R6).
- Every request has one ID, in the web's and the API's logs, and its trace covers Next.js, the API, Redis, Postgres and the booking email (R7 to R13).
- Three Grafana dashboards, two service level objectives and ten alert rules, all in git (R16 to R18).
- Prometheus, Tempo and Grafana run on staging, inside a new memory budget, and locally with one command (R19 to R23).

**Not in this spec:** sending alerts to a person, collecting logs in one place, and a public Grafana (section 4).

**At a glance**

- **Key decision:** The request ID is the OpenTelemetry trace ID, chosen over the API's own counter-style ID. One value then joins a visitor's page, every log line and the trace, and it travels through the outbox to the worker. Traefik removes the header that would let a visitor choose it.
- **Result:** one ID follows a booking from the page to its email. With metrics and traces on, a cached search still answers in 0.86 ms at p95. With all monitoring off on staging, searching and reserving still worked (section 11).
- **Read first:** 6.2 One ID for a request.

## 2. Why

The only way to see inside staging is `kubectl logs`.

- **The site can fail and look healthy.** With the API stopped, `/search` still answers `200`, with an error message in the page.
- **Nothing connects the logs.** The web logs `api call failed` without an ID. The API has a `request_id` on its request line, but not on its error lines.
- **Silent failures.** If hold expiry stops, rooms stay blocked. If the relay or a consumer stops, so do emails.
- **Earlier specs left questions here:** cache hit rate (013), outbox and consumer lag and a worker health check (012), certificate and disk warnings (007).

Production (017) and load tests (018) need these numbers too.

## 3. Concepts

In [`docs/learn/014-observability.md`](../learn/014-observability.md): metrics, logs and traces, RED, histograms, cardinality, trace context, SLOs and burn rate.

## 4. Scope

**In scope**

- `api/internal/telemetry`; metrics and spans in the API and the worker; spans in the Next.js server.
- Migration `000007`: a nullable `traceparent` column on `outbox_events`.
- `deploy/base/monitoring/`: Prometheus, Tempo, Grafana, rules and dashboards; a Compose profile.
- Access to node and Traefik metrics, staging checks, runbook sections and a drill.

**Out of scope**

- **Sending alerts** (email, chat, paging): spec 017. Until then they show on a dashboard.
- **Collecting logs** (Loki): its agent reads files on the node, which this namespace's Pod Security level refuses (007 R17). On one node, `kubectl logs` and the request ID are enough.
- **A public Grafana:** a second public application to patch. Spec 019 can publish screenshots.
- Browser monitoring, profiling (018), and metrics from inside Postgres and Redis.

## 5. Requirements

"Route" means the chi pattern, such as `/hotels/{id}`. "Request ID" means the 32 hexadecimal characters of a W3C trace ID.

| ID | Requirement |
| --- | --- |
| R1 | WHEN `METRICS_PORT` is set, THE API and the worker SHALL each serve `GET /metrics` in Prometheus format on that port only. THE API's own port SHALL keep answering `404` for it. |
| R2 | WHEN the API finishes any request except `/healthz` and `/readyz`, IT SHALL count it exactly once in `roomlock_http_request_duration_seconds`, labelled `method` (`GET`, `POST` or `other`), `route` (or `unmatched`) and `code` (the status, or `499` when the caller left first). |
| R3 | 1,000 requests with different unknown paths, hotel IDs and methods SHALL create no more time series than one request of each kind. |
| R4 | THE API and the worker SHALL report the other metrics in 6.1. A counter whose event hasn't happened yet SHALL show `0`, not be missing. |
| R5 | WHEN Postgres is down or doesn't answer, `GET /metrics` SHALL still answer `200` within 3 seconds, without the two outbox gauges. |
| R6 | THE worker SHALL serve `GET /healthz` on `METRICS_PORT`: `200` while each consumer's loop has moved in the last 60 seconds, else `503`. An outage of Postgres or the broker SHALL NOT make it `503`. It is the worker's liveness probe on staging. |
| R7 | Every page or action the web app serves SHALL have one request ID, which its `api call failed` line and every API log line written for it SHALL carry as `request_id`. A request that reaches the API without a valid `traceparent` SHALL get a new ID. |
| R8 | THE trace of a search page whose search misses the cache and runs its own query SHALL hold the web's page span, the API's request span under it, and Redis and Postgres spans under that. THE trace of a booking confirmed or cancelled within its own request SHALL also hold one span per consumer, whose log lines carry the same `request_id`. |
| R9 | WHEN an event has no `traceparent` or a malformed one, THE worker SHALL process it as today, under a new request ID. |
| R10 | WHEN a visitor sends `traceparent` or `tracestate`, THE web app SHALL NOT receive them on staging. Since [017](017-production-release.md) R20, the web app also drops them itself. |
| R11 | Health checks of any process, `/metrics`, background sweeps and the relay's polling SHALL create no traces. |
| R12 | No span, metric or log line SHALL contain an email address, password, session token, cookie, visitor's IP address, payment method or reference, idempotency key, SQL parameter value, or Redis value. |
| R13 | WHEN Tempo is down, hangs or refuses data, every page, action, API request and event SHALL get the same result as with Tempo up, and each Go process SHALL log at most one `warn` line a minute about it. At shutdown, THE API and the worker SHALL spend at most 2 seconds sending what is left, even though their context is cancelled. |
| R14 | THE API and the worker SHALL read `METRICS_PORT`, then `OTEL_EXPORTER_OTLP_ENDPOINT`, after their existing variables. Unset or empty: no metrics port, or IDs without sending traces. Otherwise the first SHALL be a port as 012 R16 defines one, different from the API's `PORT`; the second SHALL be `http://` or `https://` with a host and no path, query or user. Anything else SHALL stop the process with an error naming the variable. THE web app SHALL log one line for a malformed endpoint and send no traces. |
| R15 | WITH metrics on and traces sent, a cached search SHALL have p95 under 5 ms (013 R11's limit) and at most 1 ms above the same build with neither (6.6). |
| R16 | Grafana SHALL load three dashboards from git: **Overview**, **Dependencies** and **Requests** (6.4). Anyone who reaches Grafana SHALL read them without signing in and SHALL NOT be able to save anything. Every metric that the dashboards and rules name SHALL exist in staging's Prometheus. |
| R17 | Overview SHALL show two objectives over the last 7 days: **(a)** 99.5% of API requests succeed, where `5xx` and `499` fail; **(b)** 95% of `GET /hotels` requests take at most 100 ms (002 R15's limit). Without requests it SHALL show "no data". |
| R18 | Prometheus SHALL evaluate 6.5's ten alerts, and Overview SHALL list those firing. Each SHALL fire in a unit test on the failure it names, and stay quiet on a healthy, idle system. |
| R19 | Staging SHALL run one pod each of Prometheus, Tempo and Grafana within the namespace's Pod Security level. Prometheus SHALL keep at most 15 days or 1 GB. Tempo SHALL keep 7 days and accept at most 20 kB/s on average. Both SHALL keep their data when their pod restarts. |
| R20 | (The node's number is superseded by [spec 017 R6](017-production-release.md): 8,192 MiB with both environments.) THE memory limits of all Roomlock pods SHALL add up to at most 3,584 MiB and the node SHALL use at most 5,632 MiB, replacing 012 R21's numbers. |
| R21 | None of the three SHALL be reachable from the internet. Prometheus's service account SHALL only list nodes and read their metrics. |
| R22 | WHILE all three are stopped, a search and a hold SHALL still work. A deploy SHALL NOT wait for them. |
| R23 | `make up` SHALL start what it starts today. `make up-monitoring` SHALL also start the three, with staging's rules and dashboards. |

### Edge cases and failure modes

- **`traceparent`** that is empty, malformed, repeated or too long counts as missing. The API trusts a valid one, because only the web app can reach it (007 R14).
- **`499` is a failure.** Next.js doesn't cancel an API call when a visitor closes the tab. It gives up only at its own time limit (006 R3), and then the visitor sees an error. The API's response to such a call doesn't change.
- **Some traces are shorter than R8's.** A cached search has no Postgres span, a city that 013 R2 doesn't cache has no Redis span, and a search that joined another's query (013 R7) has the query in the other's trace. A booking that the reconciler confirms stores no `traceparent`, so its events start a new trace (R9).
- **A panic** counts as `500` (001 R9).
- **An API that is down reports no errors,** so `ApiDown` watches for a missing target.
- **The first error after a restart** can go uncounted, because a series that starts at 1 shows no increase. The log line is still there.
- **Two API pods during a deploy** are two targets: requests are summed, and the outbox gauges, which read one table, use `max`. An old pod's events have no `traceparent` (R9).
- **Too many spans:** the process's queue drops new ones at 2,048, and Tempo refuses what is over its limit (R13).

**Before review** ([prevention rules](../../CONTRIBUTING.md#prevention-rules) P2, P4):

- [x] P2: the inputs are two variables (R14, in order), `traceparent` from HTTP and from an event (R7, R9, above), and labels taken from requests (R2, R3).
- [x] P4: 6.6 names R15's request, data, counts and warm-up.

### Assumptions

- k3s's kubelet serves container and disk metrics at `/metrics/cadvisor`, with a certificate that the cluster's own CA signed. PR 5 confirmed it on a throwaway k3s of staging's version; R16's check confirms it on staging.
- Staging keeps one node and little traffic, so every trace can be kept (6.3).

## 6. Design

"Prototype" below is a throwaway version run against the real app, with Redpanda, Traefik v3.7.15 and the images in 6.3 (4 cores, amd64, default seed).

### 6.1 Metrics

`telemetry` uses `prometheus/client_golang` with a registry that is passed in, like the logger. The metrics port has its own `http.Server`, opened before the API listens.

| Metric | Labels | Source |
| --- | --- | --- |
| `roomlock_http_request_duration_seconds` | `method`, `route`, `code` | Middleware around the recoverer. Buckets: the library's defaults, which include 0.1 (R17 b), plus 0.001 |
| `roomlock_search_cache_lookups_total` | `result`: `hit`, `miss`, `error`, `bypass` | Each search once, by its first Redis read; `bypass` is a city 013 R2 doesn't cache |
| `roomlock_db_pool_connections` | `state`: `acquired`, `idle`, `max` | `pgxpool.Stat()` |
| `roomlock_db_pool_waits_total`, `roomlock_db_pool_wait_seconds_total` | none | `EmptyAcquireCount`, `EmptyAcquireWaitTime` |
| `roomlock_outbox_unpublished_events`, `roomlock_outbox_oldest_unpublished_age_seconds` | none | The query below, on each scrape of the API |
| `roomlock_consumer_events_total` | `consumer`; `result`: `applied`, `duplicate`, `skipped`, `failed` | The worker; `failed` counts attempts |
| `roomlock_task_last_success_timestamp_seconds` | `task`: `hold-expiry`, `booking-reconciler` | Set at start and after each sweep without an error, so a task that never works also goes stale |

Bookings need no metric of their own: `POST /bookings` by `code` separates confirmed (`201`), pending (`202`) and declined (`402`).

```sql
SELECT count(*), COALESCE(EXTRACT(epoch FROM clock_timestamp() - min(created_at)), 0)
FROM outbox_events WHERE published_at IS NULL;
--  0 | 0        (empty queue; uses outbox_events_unpublished_idx, 0.06 ms)
```

**P3:** `min` over no rows is `NULL`; `COALESCE` makes it `0`, scanned into a `float64`. The query has a 2-second limit. When it fails, the collector leaves both gauges out. Returning the error to the library would turn the whole page into a `500` (R5).

**Consumer lag** comes from Redpanda's own `/public_metrics` on port 9644, on by default.

**The worker's heartbeat (R6).** `PollFetches` waits forever on an idle topic, so each poll gets a 10-second limit, whose error isn't logged. A loop beats after every poll, record and failed attempt. The longest healthy gap is one attempt and one back-off: 35 seconds (012 R10).

### 6.2 One ID for a request

```mermaid
sequenceDiagram
    participant V as Visitor
    participant T as Traefik
    participant W as Next.js
    participant A as API
    participant P as Postgres
    participant K as Worker
    V->>T: GET /search (any traceparent is removed)
    T->>W: request
    W->>A: traceparent: 00-<request ID>-<span>-01
    A->>P: queries, as spans
    Note over A,P: a booking also stores traceparent<br/>in its outbox row
    P-->>K: relay sends it as a Kafka header
```

**Web.** `src/instrumentation.ts` starts the OpenTelemetry SDK, also without an endpoint, because the IDs come from it. Next.js then makes its page and fetch spans itself. In `client.ts`, `call` adds the `traceparent` header and `request_id` in its log line. Next.js trusts an incoming `traceparent`, so without R10 a visitor could take another request's ID or turn recording off.

**Traefik.** The existing `headers` middleware gains one field; an empty value removes the header. In the prototype, a chosen ID reached the API's log when sent around this middleware, and not through it.

```yaml
    customRequestHeaders:
      traceparent: "" # spec 014 R10: a visitor doesn't choose the request ID
      tracestate: ""
```

**API.** A middleware replaces chi's `RequestID`: it reads `traceparent`, starts the request span and records the metric. A small `slog.Handler` adds `request_id` from the context, so handlers log with `logger.ErrorContext(r.Context(), …)`. A panic becomes a log line too, instead of text on stderr. A health check gets an ID but no span.

**Postgres and Redis.** `otelpgx` records SQL text with its `$1` placeholders, not the values. `redisotel` records whole commands by default, so the prototype put a stored 5 kB page in a span; `WithDBStatement(false)` keeps only the command's name (R12).

**What starts a trace (R11).** In the Go processes, a sampler records a span without a parent only when its kind is `server` or `consumer`. Otherwise each of the relay's two polls a second would be a trace. In the web app, Kubernetes checks `/` about 37,000 times a day. Both probes in `web.yaml` change to `/?probe`, which renders the same page, and a sampler drops a request with exactly that target. In the prototype, `/?probe` left no span, and `/` and `/search` did.

**The outbox.** `traceparent TEXT` is nullable and has no `CHECK`: a bad value must never roll back a booking. `writeEvent` stores the current context, or `NULL` without one (the reconciler). The relay copies it to a Kafka header, or adds none for `NULL`; the message body (012 R3) doesn't change. The consumer's span has the booking request as its parent, and covers every attempt at the event.

**Tempo down (R13).** A wrapper around each Go exporter logs an error at most once a minute and returns none, so the SDK has nothing to report through its global error handler. Each batch is tried once: the exporter's own retries would hold up its only sender for a minute while the queue fills. The web app's exporter fails silently. In the prototype, pages took the same time with Tempo closed or hanging.

**Shutdown (P13).** The last flush runs after the server and the loops have stopped, on `context.WithoutCancel` with a 2-second limit. The API then needs at most 5 + 10 + 2 of its 20 seconds, the worker 5 + 5 + 2. The web app has no flush: it sends its spans every second, so 007's 5-second pause before `SIGTERM` covers them. In the prototype, spans 2 seconds old had arrived, and newer ones were lost.

### 6.3 Prometheus, Tempo and Grafana

| | Image | Limit | Prototype's peak | Volume |
| --- | --- | --- | --- | --- |
| Prometheus | `prom/prometheus:v3.17.0` | 256 MiB | 133 MiB, 7,600 series | 2 GiB |
| Tempo | `grafana/tempo:3.1.2` | 256 MiB | 117 MiB | 5 GiB at `/var/tempo` |
| Grafana | `grafana/grafana:13.4.1` | 512 MiB | 490 MiB, 159 MiB of it inactive file cache | none |

The load was 19 pages a second for 75 seconds, with three dashboard readers. With 384 MiB, Grafana sat at its limit and kept re-reading files. Today's limits are 2,560 MiB, so these add up to R20's 3,584; the node's number grows by the same 1,024.

- **Pods:** Prometheus and Tempo are StatefulSets with `podManagementPolicy: Parallel`, so that a deploy also replaces a pod that never became ready. Grafana is a Deployment. Each runs as its image's user, with a read-only root filesystem and no capabilities.
- **Targets**, every 15 seconds: headless Services `api-metrics` and `worker-metrics` on port 9464, read through DNS. Both pods of a rolling deploy are found, and Prometheus needs no right to list pods. Traefik, cert-manager and Redpanda have fixed names.
- **Node metrics:** `deploy/cluster/` gains a `prometheus` ServiceAccount and a ClusterRole: `get`, `list` and `watch` on `nodes`, `get` on `nodes/metrics`. Not `nodes/proxy`, which also allows running commands in pods. Prometheus checks the kubelet's certificate against its service account's `ca.crt`, never with `insecure_skip_verify`, because it sends its token. It keeps only the four container metrics that 6.5 uses, because the prototype's series count has none from Kubernetes. The CI deployer could start a pod with this account, and would gain only that read access.
- **Traefik** collects metrics already; `metrics.prometheus.service.enabled: true` in `traefik-config.yaml` adds the Service to read them from.
- **Tempo's disk:** local-path volumes don't enforce their size, so `rate_limit_bytes: 20000` protects the disk, with `burst_size_bytes: 2000000` for about 470 pages at once. A page makes about 4.2 kB of spans, stored at about a third. A full week at the limit is 12 GB in and about 4 GB on disk. The deploy's probe stays under 17 kB/s.
- **Grafana access:** no Ingress. The runbook gives one command: an SSH tunnel with a port-forward. Anonymous visitors are viewers, the only role 13.4 allows them. The login form and the admin user are off, so there is no password to keep.

### 6.4 Dashboards

JSON files in `deploy/base/monitoring/dashboards/`, used by staging and Compose.

- **Overview:** firing alerts; both objectives, which a rule computes once a minute, and the error budget left; rate, errors, p50 and p95 per route; visitors' requests by status at Traefik.
- **Dependencies:** cache hit rate; pool; outbox; consumer lag and results; task ages; each container's memory against its limit; disk.
- **Requests:** slow and failed traces, and a `request_id` box that shows one. Viewers can't open Grafana's Explore page, so this replaces it. In the prototype, a viewer pasted an ID from the API's log and saw the page's spans down to the SQL.

### 6.5 Alerts

`deploy/base/monitoring/rules.yaml`. A draft of all ten passes `promtool test rules`.

| Alert | Fires when |
| --- | --- |
| `ApiDown`, `WorkerDown` | No target of that job answers for 2 minutes |
| `ApiErrorBudgetBurn` | Over 7.2% of requests failed in both the last hour and the last 5 minutes, and at least 5 did |
| `SearchSlow` | Over 25% of searches took more than 100 ms in both windows, out of at least 20 in the hour |
| `OutboxStuck` | The oldest unpublished event has been over 2 minutes old for 2 minutes |
| `ConsumerLagging` | A consumer group has been behind for 10 minutes |
| `TaskStale` | Hold expiry or the reconciler last succeeded over 2 minutes ago (both run every 15 seconds) |
| `CertificateExpiring` | `web-tls` has under 14 days left (007 R13) |
| `DiskAlmostFull` | The disk is over 85% full for 10 minutes. Kubernetes deletes old images from 85%, so that didn't help |
| `MemoryNearLimit` | A container uses over 90% of its limit for 10 minutes |

Without requests in its window, an objective has no result: each ratio's denominator ends in `> 0`, because a counter that stands still would give `0 / 0`, which is `NaN` (R17).

7.2% is 14.4 times objective (a)'s 0.5%: an hour of it spends 8.6% of a week's budget. The minimum counts are there because one failure in three requests on a quiet site isn't an outage.

```yaml
- record: roomlock:api_error_ratio:rate1h
  expr: >-
    (sum(rate(roomlock_http_request_duration_seconds_count{code=~"5..|499"}[1h])) or vector(0))
    / (sum(rate(roomlock_http_request_duration_seconds_count[1h])) > 0)
- alert: ApiDown
  expr: absent(up{job="api"} == 1) # also when DNS returns no pod
  for: 2m
- alert: ConsumerLagging
  expr: >-
    scalar(sum(redpanda_kafka_max_offset{redpanda_topic="booking-events"}))
    - (sum by (redpanda_group) (redpanda_kafka_consumer_group_committed_offset{redpanda_topic="booking-events"})
      or label_replace(vector(0), "redpanda_group", "roomlock-email", "", "")
      or label_replace(vector(0), "redpanda_group", "roomlock-analytics", "", "")) > 0
  for: 10m
```

Redpanda reports no committed offset for what a group never committed. So `ConsumerLagging` subtracts sums, and counts a group with no offset at all as `0`. [Spec 015](015-experiment-service.md) R20 adds `roomlock-experiments` to the rule. The rules file records the difference first, because Dependencies shows it too. **P1**, with `promtool`:

```
partition 0 read, one message in partition 1 that the email group never committed
  max_offset - on(redpanda_partition) group_right() committed_offset > 0   →  (nothing)
  the rule above                                                           →  roomlock-email
5 messages, and the email group never committed anything
  the rule without its two label_replace lines                             →  (nothing)
  the rule above                                                           →  roomlock-email
API counters that exist but stand still
  the ratio without "> 0"                                                  →  NaN
  the ratio above                                                          →  (nothing)
```

### 6.6 Measurement (R15)

Two API processes of one commit, with neither variable and with both, Tempo running; local Postgres and Redis, default seed. `GET /hotels?city=Bangkok&checkIn=<today+7>&checkOut=<today+9>&guests=2`, one at a time: 200 uncounted, then 3,000, alternating for 3 rounds; the slowest round counts. The prototype against `main`:

| | p50 | p95 |
| --- | --- | --- |
| `main` | 0.32 ms | 0.46 ms |
| Metrics and traces | 0.38 ms | 0.60 ms |
| Traces, Tempo unreachable | 0.34 ms | 0.49 ms |

## 7. Alternatives and trade-offs

| Option | Pros | Cons | Decision |
| --- | --- | --- | --- |
| Trace ID as request ID (chosen) vs a separate `X-Request-Id` | One value for logs and traces | Must be guarded at the edge | Trace ID (R10) |
| Tempo (chosen) vs Jaeger | Keeps traces on disk; works fully in Grafana | A little more memory | Tempo. Grafana 13.4's health check fails on Jaeger 2.23 (`404`), whose memory store empties on restart |
| Our node (chosen) vs Grafana Cloud | Everything in git; no outside account or token | 1 GiB of memory | Our node has 12 GB |
| `client_golang` (chosen) vs OpenTelemetry metrics | What Prometheus documents | A second library beside tracing | `client_golang` |
| Plain manifests (chosen) vs kube-prometheus-stack | Fits the deployer's narrow role | We write the dashboards | Plain. The chart needs cluster-wide objects a deploy may not create |
| A metrics port (chosen) vs `/metrics` on 8080 | Stays out of the API contract; the worker needs a port anyway | One more port | Its own port |
| Objectives at the API (chosen) vs at Traefik | Sees failures that a page hides behind a `200` | Misses a dead web app | API; Overview shows Traefik too |

## 8. Test plan

| Requirement | How it is proven | Test name or measurement | Fails when |
| --- | --- | --- | --- |
| R1 | Both whole processes on free ports | `TestAPI_R1_MetricsOnTheirOwnPort`, `TestWorker_R1_ServesMetrics` | `/metrics` is on the API's port, or not on its own |
| R2 | Table: found, unknown path, wrong method, panic, health check, caller gone | `TestHTTPMetrics_R2_CountsEachRequestOnce` | A request counts twice or never, or has the wrong `code` |
| R3 | 1,000 odd requests, then count the series | `TestHTTPMetrics_R3_SeriesStayBounded` | A label holds a path, ID or raw method |
| R4 | One test per source, from a scrape before anything happened | `TestMetrics_R4_*` | A metric doesn't move, moves twice, or starts missing |
| R5 | Postgres on a closed port, and on one that never answers | `TestMetrics_R5_ScrapeWithoutPostgres` | The scrape fails, takes over 3 s, or loses other metrics |
| R6 | Fake clock: a stuck handler, no broker, no Postgres, an idle topic | `TestWorker_R6_Healthz` | A stuck loop stays `200`, or anything else gives `503` |
| R7 | A failing dependency on every route; 5 kinds of bad `traceparent` | `TestLogs_R7_EveryLineHasTheRequestID`, `TestTrace_R7_BadTraceparentStartsNew` | A handler logs without the context, or a bad header breaks a request |
| R7 | Vitest, fake `fetch` | `'014 R7: API calls and their log line carry the request ID'` | The header or log field is missing, or they differ |
| R8 | Playwright on the real stack, with a small OTLP receiver; the test's own dates, so the search can't be cached | `'014 R8: one trace from the page to Postgres'` | The web and the API make two traces, or a layer has no span |
| R8 | Booking and cancellation through Postgres, the relay, `kfake` and both consumers | `TestTrace_R8_BookingReachesTheWorker` | The ID is lost in the row, the header or the consumer |
| R8, R9 | Rows with a `traceparent`, a malformed one and `NULL` | `TestRelay_R8_TraceparentHeader` | The relay drops or changes a value, or sends a header for `NULL` |
| R9 | Events with no header and a malformed one | `TestConsumer_R9_EventWithoutTraceparent` | The event is skipped or retried, or has no ID |
| R10 | After every deploy: a page for a random 18-digit hotel ID, with a chosen request ID, then that path's line in the API's log | `014 R10: a visitor can't choose the request ID` | The line has the chosen ID, or there is no line |
| R11 | Health checks, a scrape, each sweep and the relay, with Redis on | `TestTrace_R11_BackgroundWorkMakesNoTraces` | Any span is exported |
| R11 | The R8 stack test's receiver: request the path of both probes in `web.yaml`, then `/` | `'014 R11: health checks of the web app make no traces'` | A probe's path makes a span, or `/` makes none |
| R12 | Sign-up, sign-in, hold and booking with known secrets, then a search of all output | `TestTelemetry_R12_NoPrivateValues` | One appears, as with `redisotel`'s default |
| R12 | The R8 stack test's receiver, for a sign-in | `'014 R12: web spans hold no private values'` | A form field, cookie or address is in a span |
| R13 | Tempo as a closed port, one that never answers, and one that answers `429` | `TestTelemetry_R13_TempoDown` | A result changes, or two `warn` lines come within a minute |
| R13 | Playwright with the mock API and its own `next start` per case: Tempo closed, and hanging. A page, then a sign-in | `'014 R13: pages and actions work without Tempo'` | Either fails or waits for Tempo |
| R13 | Cancel the API's and the worker's context with spans waiting; a good and a hanging receiver | `TestTelemetry_R13_FlushAfterCancel` | The spans are lost, or the exit takes over 2 s longer |
| R14 | Table: unset, empty, whitespace, ports 0 and 65536, `PORT`'s value, no scheme, a path, a user, both bad | `TestLoad_R14_Telemetry` | A bad value starts the process, or the error names the wrong variable |
| R14 | Vitest | `'014 R14: a malformed endpoint sends no traces'` | The web app fails to start, or logs per request |
| R15 | Measured as in 6.6 | PR 2's body and section 11 | A p95 passes either limit |
| R16 | Every `roomlock_` name in dashboards and rules is registered | `TestDashboards_R16_KnownMetrics` | A renamed metric leaves a panel empty |
| R16 | Admin check: look up every metric named; try to save a dashboard | `014 R16: every metric exists and nobody can edit` | An outside metric is missing, or the save works |
| R17 | `promtool test rules` in CI: both objectives with failures, without failures, without requests, and with counters that stand still | `014 R18: alert rules fire when they should` | An objective has the wrong value, or an idle one shows a number |
| R18 | The same run: each alert failing, healthy, and idle with counters that exist and stand still; a group that never committed | `014 R18: alert rules fire when they should` | An alert misses its failure or fires with no traffic |
| R19 | Admin check: flags; restart both pods, then find an older sample and trace | `014 R19: metrics and traces survive a restart` | Data isn't on the volume, or a retention, rate or burst limit isn't set |
| R20 | The existing admin check, with the new numbers | `012 R21: memory limits and node usage fit the budget` | Either number is passed |
| R21 | The existing port check, which also tries 3200, 4318, 9090 and 9464 | `007 R14: only ports 22, 80, 443 and 6443 are open` | One of them answers |
| R21 | Admin check: the type of the three Services, and every Ingress and IngressRoute | `014 R21: monitoring has no way in from outside` | A Service isn't `ClusterIP`, or a route names one |
| R21 | `kubectl auth can-i` as the service account | `014 R21: Prometheus can only read node metrics` | The account can read Secrets or use `nodes/proxy` |
| R22 | Drill by Art; PR 5's own deploy, which runs before Prometheus can start (section 9) | Runbook "Drill: monitoring down", section 11 | A search, a hold or that deploy fails |
| R23 | CI: `docker compose config` with and without the profile; `promtool check config` | `014 R23: monitoring configuration is valid` | `make up` starts one of the three, or a file is missing or broken |

**Isolation (P11).** Every Go test builds its own registry, tracer provider and exporter; none sets OpenTelemetry's globals. Tests that write bookings or run sweeps take the locks of specs 009 to 012 (20091 to 20093). R4's outbox gauges count a whole table, so that test gets its own database, like `TestAPI_R4_WritesReachTheCache`. The stack test finds spans by its own request ID. In the admin list, R19 restarts pods, so it runs last.

## 9. Tasks

- [x] PR 1: metrics, their port and the worker's `/healthz` (R1 to R6, and R14 for `METRICS_PORT`). 012 R16's "reads no other variable" gets a pointer here.
- [x] PR 2: request IDs, spans and logs in the Go API, with the exporter, sampler and flush (R7, R11 to R15).
- [x] PR 3: the web app's spans, Traefik's header rule and its check, migration `000007` and the worker's spans (R7 to R10, and R11 to R14 for the web, with the new probe path).
- [x] PR 4: rules and their tests, dashboards, the Compose profile and the CI step (R16 to R18, R23).
- [x] PR 5: staging: manifests, the two variables, the service account, the budget, checks, runbook and drill (R16, R19 to R22). 012 R21 gets a pointer to R20. After merging, Art re-runs `bootstrap.sh`; until then Prometheus has no pod.

## 10. Risks and open questions

- **Nobody is told when an alert fires.** Someone has to open Grafana. Accepted until 017.
- **Monitoring shares the node it watches,** so it can't report that node's death. 017 can add an outside check.
- **`MemoryNearLimit` may be too eager** for Redpanda, which reserves 1 GiB of its 1,280 MiB. Grafana is closer than the prototype suggested: on PR 5's k3s, the alert's metric peaked at 422 MiB, 82%. On staging, both use about 40% or less when the site is quiet (section 11), so the threshold stays.
- **Any pod in the cluster can read Prometheus and Tempo,** as with Redpanda and Redis today. Spec 017 decides on network policies.
- **OpenTelemetry's JavaScript packages must match:** api 1.10, SDK 3 and exporter 0.303 install together, and other mixes didn't. They get one Dependabot group.

No [BLOCKING] questions.

**Before review** ([prevention rules](../../CONTRIBUTING.md#prevention-rules) P1, P3, P9, P10, P11):

- [x] P1: the outbox query (6.1) and the lag rule (6.5) were run, with their results.
- [x] P3: an empty outbox, a failed query, a missing `traceparent` and a missing offset are in 6.1, 6.2 and 6.5.
- [x] P9: each fact is written once, and CI's limits hold. Sections 1 to 10 are about 5,200 words, over the 4,000 target: 23 requirements across three processes need their rows.
- [x] P10: every row says when its test fails. The implementation PRs break the code once per new test.
- [x] P11: see "Isolation" in section 8.

## 11. Outcome

Shipped in five PRs from 2026-12-26 to 2026-12-28: [#165](https://github.com/artaro/roomlock/pull/165) (metrics and the worker's health check), [#166](https://github.com/artaro/roomlock/pull/166) (request IDs and traces in the API), [#170](https://github.com/artaro/roomlock/pull/170) (traces from the web page to the booking email), [#171](https://github.com/artaro/roomlock/pull/171) (dashboards, alert rules and local monitoring) and [#172](https://github.com/artaro/roomlock/pull/172) (staging). No requirement changed after approval.

**Measurements**

R15, as in section 6.6 (a cached search, 4 cores, Postgres 16, Tempo 3.1.2, from #166). "Neither" still counts the metrics, about 0.6 µs a request, because `METRICS_PORT` only opens the port:

| Round | Neither: p50 / p95 | Metrics and traces: p50 / p95 |
| --- | --- | --- |
| 1 | 0.52 / 0.85 ms | 0.52 / 0.83 ms |
| 2 | 0.53 / 0.84 ms | 0.47 / 0.80 ms |
| 3 | 0.52 / 0.86 ms | 0.50 / 0.86 ms |

The limits are a p95 of 5 ms and at most 1 ms more than "neither". The differences here are noise.

On staging, 2026-12-28:

- **R10, R21 (every deploy):** #172's deploy passed all 14 checks, including `014 R10: a visitor can't choose the request ID` and the port check with the four new ports.
- **R16, R19 to R21 (Art's run on the server):** `verify-staging.sh admin` passed all 13 checks.
- **R22 (deploy):** #172's deploy ran before Prometheus could start. None of its 46 probe requests failed.
- **R22 (Art's drill):** with all three stopped, searching and reserving a room worked. The API logged two `traces not sent` lines, 100 seconds apart (R13).

Memory on staging, read once with `kubectl top`, about 5 minutes after the admin check restarted Prometheus and Tempo:

| Pod | Used | Limit | Share |
| --- | --- | --- | --- |
| Postgres | 214 MiB | 512 MiB | 42% |
| Grafana | 205 MiB | 512 MiB | 40% |
| Redpanda | 426 MiB | 1,280 MiB | 33% |
| Prometheus | 47 MiB | 256 MiB | 18% |
| Web | 62 MiB | 384 MiB | 16% |
| Tempo | 28 MiB | 256 MiB | 11% |
| Worker | 7 MiB | 64 MiB | 11% |
| Redis | 6 MiB | 64 MiB | 9% |
| API | 10 MiB | 256 MiB | 4% |

The node used 4,058 MiB of R20's 5,632. No pod is near `MemoryNearLimit`'s 90%, so the threshold stays. The reading is of a quiet site: under dashboard load on a test cluster, Grafana reached 422 MiB (82%).

**What surprised us**

- **A broken monitoring pod would have stayed broken.** By default, a StatefulSet doesn't replace a pod that never became ready, even when the next deploy corrects it. Review 1 of #172 found this, and it became rule P14. Staging's Postgres and Redpanda still have the weakness, because Kubernetes can't change that setting on an existing StatefulSet.
- **Retrying can lose more than giving up.** The trace exporter retries a refused batch for up to a minute, and nothing else is sent meanwhile. We turned retries off: one batch is lost, and the next one goes out.
- **Tracing libraries can record private data by default.** The Redis one stores whole commands, values included. R12's test searches all output for known secrets.
- **An idle site broke the first alert rules.** A counter that stands still made an error ratio `NaN`, and a consumer that never committed had no lag to alert on. Every rule now has an idle test case.

**Reviews ([ADR 0008](../adr/0008-two-reviews-at-most.md))**

| | PRs | Reviews per PR | Blockers | Should-fix | Third reviews |
| --- | --- | --- | --- | --- | --- |
| 013's code PRs | 3 | 2, 2, 1 | 0 | 2 | none |
| 014's code PRs | 5 | 1, 1, 1, 1, 2 | 0 | 1 | none |

The spec PR (#159) is the first under the two-review limit. It took two reviews, like the four spec PRs before #136, which took three.

**What we would do differently:** run the staging manifests on a throwaway k3s from the start, broken pods included. The prototype used containers without Kubernetes, so it couldn't show the StatefulSet problem. For later specs: the memory limits add up to exactly 3,584 MiB, so any new pod needs a new budget first, and nobody is told about an alert until spec 017.

## 12. Interview notes

In [`docs/learn/014-observability.md`](../learn/014-observability.md), written when the spec is Done.

## 13. Further reading

In [`docs/learn/014-observability.md`](../learn/014-observability.md).

## Changelog

- 2026-12-26: Draft created and opened for review.
- 2026-12-26: Review 1 (6 should-fix, 6 nits). R8 is limited to searches that run their own query and bookings settled in their own request. New probe path for the web app (R11), idle and never-committed cases in the rules (R17, R18), and tests for the web app without Tempo (R13) and for routes to monitoring (R21).
- 2026-12-26: Review 2 was clean (3 nits, fixed). Status set to Approved; Art approves by merging.
- 2026-12-26: Implementing (PR 1, #165). No requirement changed.
- 2026-12-26: PR 2 (#166). No requirement changed. 6.2 now says that a batch of spans is tried once, that a panic is a log line, and that a health check has an ID.
- 2026-12-28: PR 3 (#170). No requirement changed. 6.2 now says that the web app makes IDs without an endpoint and that a consumer's span covers every attempt. Section 8 gains a test of the relay's header, and R13's flush test also runs the whole worker.
- 2026-12-28: PR 4 (#171). No requirement changed. 6.4 and 6.5 now say that rules record the objectives and the consumer lag, and section 8 has a row each for R17 and R18.
- 2026-12-28: PR 5 (#172). No requirement changed. Section 5's assumption about the kubelet held on a k3s of staging's version, and section 10 has Grafana's memory there. Review 1 (1 should-fix): 6.3 gives the two StatefulSets `podManagementPolicy: Parallel`.
- 2026-12-28: Done. Section 11 has the results, and section 10 keeps `MemoryNearLimit` at 90%. No requirement changed.
- 2026-12-30: R10 points to 017 R20: the web app now chooses the ID of each page request itself.
- 2026-12-30: Spec 017 PR 1 raises R20's number for the node to 8,192 MiB, because production runs beside staging. No other requirement changed.
