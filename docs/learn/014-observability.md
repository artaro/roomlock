# 014: Observability, learning notes

The contract is [spec 014](../specs/014-observability.md). This file explains the ideas behind it.

## Concepts

**Metrics, logs and traces.** Three ways to see inside a running system, each good at one question.

- A **metric** is a number over time, such as "searches per second". It is cheap to keep and answers "is something wrong, and since when?". It can't tell you about one visitor.
- A **log line** is one event with its details. It answers "what exactly happened here?", if you can find the right line among thousands.
- A **trace** is the story of one request across every service it touched, drawn as nested bars, like the Network tab in a browser's developer tools but for the server side. It answers "where did the time go?".

You usually move from left to right: a metric says searches are slow, a trace shows which step, and the logs say why. [OpenTelemetry: observability primer](https://opentelemetry.io/docs/concepts/observability-primer/).

**RED.** For anything that answers requests, watch three things: **R**ate (how many), **E**rrors (how many failed) and **D**uration (how long). Together they cover most of what a user can notice. [The RED method (Grafana)](https://grafana.com/blog/the-red-method-how-to-instrument-your-services/).

**Counters, gauges and histograms.** A counter only goes up (requests served); you look at how fast it rises. A gauge goes up and down (connections in use). A histogram counts requests into buckets such as "up to 100 ms" and "up to 250 ms", so you can ask for a percentile later. A percentile between two bucket edges is an estimate, but "how many took at most 100 ms" is exact when 100 ms is itself an edge. That is why the buckets include the limit we promise. [Prometheus: histograms and summaries](https://prometheus.io/docs/practices/histograms/).

**Pull, not push.** Prometheus visits each service every 15 seconds and reads its `/metrics` page. The service doesn't need to know who is watching, and a service that can't be read is itself a signal. The catch is that a dead service reports no errors. It reports nothing, so an alert has to look for silence too.

**Cardinality.** Prometheus keeps one time series for every combination of label values. A label with 15 routes is fine. A label with the full path is not: every hotel ID, and every random URL a bot tries, would create a new series until memory runs out. The rule is that a label's values must come from a short list we wrote, never from the request. [Prometheus: instrumentation, labels](https://prometheus.io/docs/practices/instrumentation/#do-not-overuse-labels).

**Trace context.** For two services to add to the same trace, the first one has to tell the second which trace it is in. The web standard is one header: `traceparent: 00-<trace ID>-<parent span ID>-<flags>`. Next.js sends it to the API, and the API continues the trace. The same text can travel in anything, so for a booking it sits in the outbox row, then in a Kafka header, and the email that goes out half a second later still belongs to the visitor's click. [W3C Trace Context](https://www.w3.org/TR/trace-context/).

**Whose header is it?** A visitor can send a `traceparent` too. If the site believed it, they could give their request the ID of someone else's, or mark it as "don't record". So the first server under our control removes it. This is the same lesson as `X-Real-Ip` in [spec 021](021-sign-in-limits-and-security-headers.md): a header is only worth what the last trusted hop put in it.

**Service level objective (SLO) and error budget.** An SLO is a promise with a number and a period: "99.5% of requests succeed over 7 days". The other 0.5% is the **error budget**. It turns "is this bad?" into arithmetic: while there is budget left, a few errors are fine. [Google SRE book: service level objectives](https://sre.google/sre-book/service-level-objectives/).

**Burn rate.** Alerting on every error wakes people for nothing, and alerting when the budget is gone is too late. Burn rate is how fast the budget is being spent: at 1, it lasts exactly the period; at 14.4, one hour costs 14.4 hours' worth. The alert checks a long window (an hour, so a blip doesn't count) and a short one (5 minutes, so it stops soon after the problem does). A site with little traffic also needs a minimum count, because one failure out of three requests is 33%. [Google SRE workbook: alerting on SLOs](https://sre.google/workbook/alerting-on-slos/).

**Watching must not break what it watches.** Spans are queued and sent in the background, and are thrown away when the receiver is down. A metrics page leaves out a number that it can't read and still shows the rest. Compare with failing open in [spec 013](013-search-caching.md): monitoring is worth less than the booking that it measures.

**What must stay out.** Traces and logs get copied, kept and read by more people than the database is. Recording every SQL parameter or every Redis value is convenient, and it puts emails and session tokens in a second place that nobody guards. We record the shape of a query and never its values. [OWASP logging cheat sheet: data to exclude](https://cheatsheetseries.owasp.org/cheatsheets/Logging_Cheat_Sheet.html#data-to-exclude).

## Interview notes

"Before this, the only way to see inside my staging site was to read logs, and nothing connected them. If a booking was slow, I couldn't tell whether the page, the API or the database was the cause. I also had failures that nobody would see: if the job that expires holds stopped, rooms stayed blocked and every page still looked fine.

"The main decision was to use one ID for everything. The request ID in my logs is the OpenTelemetry trace ID. Next.js creates it and sends it to the Go API in the standard `traceparent` header. For a booking, the API also saves it in the outbox row, so it travels through Redpanda to the worker. I can take one ID from a log line and see the page, the API, the SQL queries and the confirmation email. Visitors can send that header too, so Traefik removes theirs at the edge.

"The rule I cared about most is that monitoring must never break what it watches. Traces go out in the background, and if Tempo is down they are dropped. We switched off Prometheus, Tempo and Grafana on staging, and searching and reserving a room still worked. The cost was too small to measure: a cached search took 0.86 ms at p95 with and without traces.

"For alerts I started from two promises: 99.5% of API requests succeed, and 95% of searches answer within 100 ms. The rules are in git with unit tests, and each one is tested in three states: failing, healthy and idle. The idle case mattered most, because a site with no traffic divides zero by zero."

**Questions to expect**

- **Why traces, when you have logs and metrics?** A metric says that searches are slow, and a log says that one was. The trace shows where the time went.
- **Why not retry when Tempo refuses the data?** The exporter has one sender. While it retries for up to a minute, new traces fill the queue and are lost. Dropping one batch loses less.
- **How do you keep private data out of traces?** We record the shape of a query, never its values. A test signs up, signs in and books with known secrets, then searches all logs, metrics and traces for them.
- **What was the most useful review finding?** A monitoring pod that started broken would have stayed broken, even after a corrected deploy. That is how Kubernetes StatefulSets work by default. I fixed it before the first deploy and made the question part of every new service's checklist.
- **What is missing?** Nobody is paged when an alert fires, and Prometheus runs on the server it watches, so it can't report that server's death. Both wait for the production release.

## Further reading

- [Prometheus: metric and label naming](https://prometheus.io/docs/practices/naming/)
- [OpenTelemetry: traces](https://opentelemetry.io/docs/concepts/signals/traces/)
- [Next.js: OpenTelemetry](https://nextjs.org/docs/app/guides/open-telemetry)
- [Grafana Tempo documentation](https://grafana.com/docs/tempo/latest/)
- [Kubernetes: kubelet authentication and authorization](https://kubernetes.io/docs/reference/access-authn-authz/kubelet-authn-authz/)
