# Backlog

The ordered list of specs from an empty repo to the finished Roomlock. This is the only roadmap; other docs link here. Specs are written and approved **one at a time, in this order**. While one spec is being implemented, the next one may be drafted.

Each milestone ends with something demoable. Statuses use the lifecycle in [README.md](README.md#lifecycle).

| # | Spec | Delivers | Main concepts learned | Depends on | Status |
| --- | --- | --- | --- | --- | --- |
| **M1** | **Searchable catalog** | | | | |
| 001 | [Foundation](001-foundation.md) | Repo layout, Go API skeleton, Postgres migrations, Docker Compose, CI, PR workflow | Monorepo, 12-factor config, migrations, CI gates, trunk-based development | none | Done |
| 002 | [Hotel search v1](002-hotel-search-v1.md) | `GET /hotels` by city, dates and guests, with availability; seed data | Per-night inventory model, SQL CTEs and aggregates, layered architecture, unit vs integration tests | 001 | Done |
| 003 | [Search refinements](003-search-refinements.md) | Price and star filters, sorting, cursor pagination | Optional SQL filters, safe dynamic ordering, keyset pagination vs OFFSET | 002 | Done |
| 004 | [Hotel detail and availability](004-hotel-detail.md) | `GET /hotels/{id}` with rooms left and price per room type | Resource design, 404 vs 400, reusing validation | 002, 003 | Done |
| **M2** | **First live demo** | | | | |
| 005 | [Design system and mockups](005-design-system.md) | shadcn/ui + Tailwind setup, mockups of the key screens | Design tokens, accessible components, designing without a designer | none | Done |
| 006 | [Search and hotel pages](006-search-and-hotel-pages.md) | Next.js search results and hotel page wired to the API, with typed client generated from OpenAPI | OpenAPI contracts, server vs client components, loading and error states | 003, 004, 005 | Done |
| 007 | [Staging deployment](007-staging-deployment.md) | One VPS with k3s, container registry, auto-deploy of `main` to a public staging URL with HTTPS | Containers, Kubernetes basics, Ingress and TLS, continuous deployment, secrets | 006 | Done |
| 020 | [Hotel photos and amenity badges](020-hotel-photos-and-badges.md) | Self-hosted hotel and room photos, "Free cancellation" and "Breakfast included" badges on room rows and search cards | Responsive images (`srcset`, `sizes`), layout shift, lazy loading, argmin in SQL, expand-only migrations | 004, 005, 006 | Done |
| **M3** | **Booking core** | | | | |
| 008 | [Accounts and auth](008-accounts-and-auth.md) | Sign up, log in, sessions, guest and admin roles | Password hashing (argon2id), JWT vs sessions, middleware, authorization | 001, 002, 006, 007 | Done |
| 009 | [Room holds: no double booking](009-room-holds.md) | Hold a room for 10 minutes with zero oversells under a concurrency test whose load the spec fixes; idempotent requests; hold expiry | Transactions, row locks (`SELECT … FOR UPDATE`), isolation levels, idempotency keys, background jobs | 002, 004, 006, 008 | Done |
| 010 | [Payment, confirmation and cancellation](010-payment-and-cancellation.md) | Fake payment provider, confirm or release holds, cancel bookings, "My trips" | State machines, failure handling and timeouts, compensating actions | 008, 009, 020 | Done |
| 011 | [Checkout and account pages](011-checkout-and-account-pages.md) | Sign-in, checkout with hold timer, confirmation, My trips UI | Form state, optimistic UI vs server truth, auth in Next.js | 006, 008, 009, 010 | Done |
| **M4** | **Reliability and scale** | | | | |
| 012 | [Events with a transactional outbox](012-events-and-outbox.md) | Booking events published to Redpanda; email and analytics consumers | Dual-write problem, outbox pattern, at-least-once delivery, idempotent consumers | 007, 010 | Done |
| 021 | [Sign-in limits and security headers](021-sign-in-limits-and-security-headers.md) | Per-address limits on sign-in and sign-up in the API, the visitor's real address at Traefik, and security headers on every page, pulled forward from 017 because staging is public | Token buckets, losing and keeping the client's address behind a load balancer, limiting where every route meets, clickjacking and other browser defaults | 007, 008, 011 | Done |
| 013 | [Search caching](013-search-caching.md) | Redis cache-aside for search, invalidated on availability changes | Caching strategies, TTLs, cache invalidation, stampede protection | 002, 003, 007, 009, 010, 012 | Done |
| 014 | [Observability](014-observability.md) | Prometheus metrics, Grafana dashboards, structured logs with request IDs, tracing from the page to the booking email | RED metrics, SLOs and burn rate, logs vs metrics vs traces, OpenTelemetry | 001, 002, 006, 007, 008, 009, 010, 011, 012, 013, 021 | Done |
| **M5** | **Experimentation** | | | | |
| 015 | [Experiment service](015-experiment-service.md) | Deterministic variant assignment, exposure and conversion events, results with significance | A/B testing, hashing for assignment, two-proportion z-test, sample size and peeking | 008, 010, 012, 014 | Done |
| 016 | [Experiments in the product](016-experiments-in-the-product.md) | Admin screens to create and stop experiments, a results dashboard, and one live experiment on price display | Admin authorization, presenting statistics honestly, visitor cookies, counting only what was seen | 006, 008, 011, 014, 015, 021 | Done |
| **M6** | **Production and proof** | | | | |
| 017 | [Production release](017-production-release.md) | Production environment promoted by release tags with approval, backups, production rate limits and a full Content-Security-Policy (building on 021's), consent for the experiment cookie, runbook | Release management, backup and restore, rate limiting, OWASP basics | 007, 008, 012, 013, 014, 015, 016, 021 | Implementing |
| 018 | Load testing and performance | k6 scenarios for search and booking rush, measured p50/p95 against targets set in the spec, bottlenecks fixed until targets are met | Load testing, latency percentiles, indexes and `EXPLAIN ANALYZE`, profiling Go | 013, 017 | Not started |
| 019 | Case study and handoff | README case study with architecture, decisions and measured results, demo video, interview cheat sheet | Technical writing, telling the story of a system | all | Not started |

## Not yet scheduled

Items that came up while writing a spec and need a home in the order above. Each gets a number when Art picks its place. A number is never reused or shifted: an item picked up out of order gets the next free number and its row sits where it is built (020 sits in M2, after 007).

- **Deleting your own account**, with its bookings and mailbox (from 017, section 4).

## How the old GitHub issues map here

| Old issue | Now covered by |
| --- | --- |
| #2 Filters | 003 |
| #3 Sorting | 003 |
| #4 Cursor pagination | 003 |
| #5 Hotel detail | 004 |
