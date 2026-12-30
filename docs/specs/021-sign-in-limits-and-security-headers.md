# 021: Sign-in limits and security headers on staging

| | |
| --- | --- |
| Status | Done |
| Depends on | 007, 008, 011 |
| Implementation PRs | [#147](https://github.com/artaro/roomlock/pull/147), [#148](https://github.com/artaro/roomlock/pull/148), [#149](https://github.com/artaro/roomlock/pull/149) |

## 1. Summary

Staging is public, and anyone can send sign-in and sign-up requests as fast as they like. This spec limits both per client address in the Go API, makes Traefik see each visitor's real address so that the limit is per visitor and not shared by everyone, and adds the browser security headers that every page should send. It pulls this part of spec 017 forward, because the booking pages are already live.

**At a glance**

- **Key decision:** Limit in the Go API, on `POST /auth/login` and `POST /auth/signup`, keyed on the `X-Real-Ip` that Traefik sets and the Next.js server passes on, instead of a path rule at Traefik. Every route into the sign-in and sign-up Server Actions ends at those two API endpoints, so no page, path or form encoding can get around the limit; the price is a small amount of application code, and a refused attempt still costs one Next.js request.
- **Result:** on staging, a visitor who fakes a new address on every request is still refused within 11 sign-ins, while a phone on another network isn't blocked. All five headers are on every response. The new check also found a live bug: a wrong password showed the wrong message (section 11).
- **Read first:** 6.2 Rate limits.

## 2. Why

- **Sign-in is the most expensive request on staging.** Every attempt runs Argon2id at 19 MiB, and a login takes about 30 ms of CPU (008 R16) on a VM with 2 cores. Spec 008 caps concurrent hashes at 4 (R3), so a flood doesn't crash the API, but it queues every real visitor's sign-in behind it.
- **Accounts are free to create.** Spec 009 caps each user at 5 active holds (R15), but a script that signs up 100 accounts can hold 500 rooms. The spec 009 review found this (`docs/review-log.md`, #78, `other: security`).
- **Pages can be framed and sniffed.** Without `X-Frame-Options` or `frame-ancestors`, another site can load the checkout page in an invisible frame and trick a click on "Pay" (clickjacking). Without `nosniff`, a browser may guess a response's type.
- **Traefik doesn't see visitors' addresses yet.** k3s exposes Traefik through ServiceLB with `externalTrafficPolicy: Cluster`, which replaces the client's address with a cluster address on the way in. A per-address limit would then put every visitor in one bucket, so one script would lock everybody out.

## 3. Concepts

In [`docs/learn/021-sign-in-limits-and-security-headers.md`](../learn/021-sign-in-limits-and-security-headers.md): token buckets, how a client's address is lost behind a Kubernetes load balancer, why a limit belongs where every route meets, and what each security header stops.

## 4. Scope

**In scope**

- Traefik keeps the client's address (a k3s `HelmChartConfig`, applied by `bootstrap.sh`).
- Five security headers added to the existing `headers` middleware.
- A per-address token bucket in the Go API for sign-in and sign-up, a `429` in the contract for both, and the Next.js server passing the visitor's address to those two calls.
- A message inside the sign-in and sign-up forms when the API refuses, with or without JavaScript.
- Staging checks in `deploy/verify-staging.sh`.

**Out of scope**

- Production, a full Content-Security-Policy for scripts (it needs per-request nonces with Next.js), per-account lockouts, limits shared across several API replicas, and limits for every page: spec 017.
- Limits on holds and bookings: holds are already capped at 5 active per user (009 R15), and a booking needs a hold.
- CAPTCHA or email verification.

## 5. Requirements

| ID | Requirement |
| --- | --- |
| R1 | WHEN staging answers any HTTPS request, THE response SHALL carry `X-Frame-Options: DENY`, `X-Content-Type-Options: nosniff`, `Referrer-Policy: strict-origin-when-cross-origin`, `Permissions-Policy: camera=(), microphone=(), geolocation=()` and `Content-Security-Policy: frame-ancestors 'none'`. Since [017](017-production-release.md) R19, the web app sends `Content-Security-Policy` itself, with a stricter value, so a `429` or an error that Traefik makes has none. |
| R2 | WHEN R1's headers are added, THE existing `Strict-Transport-Security`, `X-Robots-Tag` and `X-Roomlock-Commit` headers SHALL keep their values (007 R6, R13, R15). |
| R3 | WHEN a request reaches Traefik on staging, THE address Traefik uses as the client, and writes into `X-Real-Ip`, SHALL be the visitor's public address, not a node or cluster address. |
| R4 | WHEN the API receives `POST /auth/login`, THE API SHALL take one token from that client key's sign-in bucket (10 tokens, refilled at 1 per minute) before it reads the body, and WHEN the bucket is empty SHALL answer `429` with `{"error":"too_many_requests"}` and a `Retry-After` header in whole seconds, without reading the body or running Argon2id. |
| R5 | WHEN the API receives `POST /auth/signup`, THE API SHALL do the same with a separate sign-up bucket (5 tokens, refilled at 1 per 12 minutes). |
| R6 | WHEN one client key has emptied either bucket, THE API SHALL still serve that key's requests from its other bucket, every other key's requests from their own buckets, and every other endpoint, including `GET /auth/me` and `POST /auth/logout`, without counting them. |
| R7 | WHEN the API picks a request's client key, IT SHALL use the `X-Real-Ip` header if it holds one valid IP address, and the connection's remote address otherwise; an IPv4 address, including one written in IPv4-mapped IPv6 form (`::ffff:203.0.113.7`), is its own key, and any other IPv6 address is keyed on its `/64`. THE Next.js server SHALL send the `X-Real-Ip` it received, unchanged, on the sign-in and sign-up calls only (since [016](016-experiments-in-the-product.md) R6, also on the exposure call), and never `X-Forwarded-For`. A client's own `X-Real-Ip` or `X-Forwarded-For` SHALL NOT change its key on staging. |
| R8 | WHEN a sign-in or sign-up Server Action runs, by whatever page, path or encoding the request reached it (`POST /login`, `POST /` with a `Next-Action` header, a form posted before JavaScript loads), THE request SHALL count against R4 or R5. |
| R9 | WHEN the API answers a sign-in or sign-up with `429`, THE form SHALL show "Too many attempts from your network. Wait a few minutes, then try again." in its error alert, keep the typed email and empty the password, both with JavaScript and before it loads. |
| R10 | WHEN a key's bucket has been full for at least 5 minutes, THE API SHALL forget that key on the next call to the same limiter that comes at least a minute after its last sweep, so memory grows with recent clients only. Without calls, nothing new is stored, so nothing needs forgetting. |

### Edge cases and failure modes

- **Repeated:** the 11th `POST /auth/login` from one key in a burst gets `429`; one minute later, one more gets through (R4). Every request counts, whether the sign-in succeeds or not.
- **Boundary:** the 10th sign-in of a burst is served and the 11th refused; for sign-up, the 5th is served and the 6th refused. A refusal is immediate: the API never holds a request to wait for the next token.
- **Empty, malformed or oversized body:** counted like any other request, because the token is taken before the body is read (R4). The existing 4 KiB body limit and validation then apply as today.
- **Order of checks** in the API: the token first (`429`), then the body and its fields (`400`), then the password (`401`) or the email's uniqueness (`409`). On the web side, the action's own field checks (011 R17) come before the API call, so a submission missing a field never reaches the API and isn't counted.
- **`X-Real-Ip` missing, empty, repeated or not an IP:** the key is the connection's remote address (R7). On staging Traefik always sets the header, so this happens only in local development and tests, where every caller is the developer. It fails closed: an attacker can't get an unlimited bucket by dropping the header.
- **Other paths:** `POST /login/` gets Next.js's `308` to `/login`, and a client that follows it is counted there. Any other page that runs the action is counted too (R8), because the count happens in the API.
- **A shared address:** visitors behind one NAT, such as an office or a mobile carrier, share a bucket. Accepted: 10 sign-ins in a burst is far above one person's need, and R9's copy says "from your network".
- **Spoofed headers:** Traefik deletes a client's `X-Real-Ip` and `X-Forwarded-For` (they come from an untrusted address) and writes its own, so the API never sees the client's values (R7).
- **The API restarts:** buckets live in memory and start full again, on every deploy too. Accepted for staging (section 10).

**Before review** ([prevention rules](../../CONTRIBUTING.md#prevention-rules) P2, P3, P4):

- [x] P2: repeated, empty, malformed, too long and boundary requests are listed above, with the order of checks.
- [x] P3: a missing `X-Real-Ip` is covered above. The `429` body is `{"error":"too_many_requests"}` with no `details`; `Retry-After` is always present on a `429`.
- [x] P4: no performance requirement. The bucket is an in-memory map lookup before any database or Argon2id work.

### Assumptions

- Staging runs one API replica (`deploy/base/api.yaml`), so one bucket per key exists. More replicas would need a shared store such as Redis (spec 017).
- The API is reachable only inside the cluster (007 R14), so only the Next.js server can set the `X-Real-Ip` the API reads.
- Traefik runs with its defaults for forwarded headers: no `forwardedHeaders.insecure` and no `trustedIPs`, so it replaces client-sent `X-Real-Ip` and `X-Forwarded-For` ([Traefik source](https://github.com/traefik/traefik/blob/v3.5/pkg/middlewares/forwardedheaders/forwarded_header.go)).
- The VM reaches the internet through Oracle Cloud's 1:1 NAT, and k3s runs without `node-external-ip`. `deploy/bootstrap-server.sh` installs k3s with `--secrets-encryption`, `--tls-san` and `--write-kubeconfig-mode`, and none of them changes how services see client addresses. With that setup, k3s documents `externalTrafficPolicy: Local` as the way to keep the client's address.
- Staging serves IPv4 only (k3s's default single-stack network).

## 6. Design

### 6.1 Real client address (R3)

A new cluster-level file, applied by `bootstrap.sh` as the cluster admin like the issuers (007 R16):

```yaml
# deploy/cluster/traefik-config.yaml
apiVersion: helm.cattle.io/v1
kind: HelmChartConfig
metadata:
  name: traefik
  namespace: kube-system
spec:
  valuesContent: |-
    service:
      spec:
        externalTrafficPolicy: Local
```

`deploy/cluster/kustomization.yaml` lists it. With `Local`, ServiceLB forwards a connection only to a Traefik pod on the node it arrived at, so it has no reason to rewrite the source address. On a one-node cluster that pod always exists. Traefik then writes that address into `X-Real-Ip` on every request it sends to the web app.

### 6.2 Rate limits (R4 to R8, R10)

**Why the API and not Traefik.** Next.js runs a Server Action whichever page the `POST` is sent to: in 15.5, `action-handler.js` forwards a request whose `Next-Action` ID belongs to another page to the page that owns it. A Traefik rule on `POST /login` would therefore miss `POST /` with the sign-in action's ID, which is public in the page's JavaScript. Matching every `POST` with a `Next-Action` header would still miss a form posted before JavaScript loads, which carries the action ID in its body. Every one of these routes ends in the same two API calls, so the API is where the count can't be avoided.

**The limiter.** A new package, `api/internal/ratelimit`, holds a map from key to token bucket behind a mutex, with `golang.org/x/time/rate` limiters and the router's injected clock (`Deps.Now`), so tests move time instead of sleeping:

```go
// Allow takes one token from key's bucket at now. When the bucket is empty it
// returns false and how long until the next token.
func (l *Limiter) Allow(key string, now time.Time) (ok bool, retryAfter time.Duration)
```

Two limiters, one per endpoint: sign-in `rate.Every(time.Minute)` with burst 10, sign-up `rate.Every(12 * time.Minute)` with burst 5. `Allow` also sweeps out keys whose bucket has been full for at least 5 minutes, at most once a minute (R10). The sweep runs only inside `Allow`, with no background goroutine, because memory can only grow when calls arrive. A middleware in `httpapi` wraps only the two routes:

```go
r.With(limit(d.SignInLimit, d.Now)).Post("/login", logIn(...))
r.With(limit(d.SignUpLimit, d.Now)).Post("/signup", signUp(...))
```

`limit` picks the key (R7), calls `Allow`, and on refusal writes `Retry-After` (seconds, rounded up, at least 1) and the `429` body before the handler reads anything. `Deps.SignInLimit` and `Deps.SignUpLimit` are `nil` in tests that build the router for other reasons, such as 008 R3's 20 concurrent sign-ins, and `nil` means no limit; `cmd/api` always sets both, which the stack test (R8) proves on the real binary.

**The key (R7).** `netip.ParseAddr` on `X-Real-Ip`; a header that is missing, repeated or doesn't parse falls back to the host part of `r.RemoteAddr`. The address is unmapped first (`addr.Unmap()`), so an IPv4-mapped IPv6 address counts as its IPv4 address and never lands in the shared `::ffff:0:0/64`. Other IPv6 keys are the `/64` prefix, because one subscriber usually holds a whole `/64` and could otherwise rotate through addresses.

**The contract (P6).** `api/openapi.yaml` gains `too_many_requests` in the `Error` enum, a shared `TooManyRequests` response with a `Retry-After` header, and `"429"` on `/auth/login` and `/auth/signup`, with a minor version bump. `contract_test.go` gets a `429` case for each.

**Passing the address on.** In `account-actions.ts`, `authenticate` reads `x-real-ip` from `headers()` and passes it to `api.logIn` and `api.signUp` as a new `clientAddress` call option; `client.ts` sends it as `X-Real-Ip` when it is set. No other call sends it, and `X-Forwarded-For` is never sent.

### 6.3 Security headers (R1, R2)

The existing `headers` middleware gains five fields and keeps its two (`stsSeconds`, `X-Robots-Tag`):

```yaml
spec:
  headers:
    stsSeconds: 31536000
    frameDeny: true
    contentTypeNosniff: true
    referrerPolicy: strict-origin-when-cross-origin
    permissionsPolicy: camera=(), microphone=(), geolocation=()
    contentSecurityPolicy: frame-ancestors 'none'
    customResponseHeaders:
      X-Robots-Tag: noindex
```

The Content-Security-Policy holds only `frame-ancestors`. It blocks framing in browsers that ignore `X-Frame-Options`, and it can't block any of the page's own scripts, styles or images.

### 6.4 Form message (R9)

`client.ts` maps a `429` to a new outcome, `{ kind: "rate_limited" }`, and `authenticate` turns it into `formError: TOO_MANY_ATTEMPTS`, a new constant in `auth-state.ts` holding R9's text. The action returns it as data, like the existing wrong-password message, so `AuthForm` (011) shows it in its alert unchanged. A form posted before JavaScript loads gets the same page back with the same state (011's progressive enhancement), so there is no separate no-JS path and no error boundary.

### 6.5 Staging checks

- `verify-staging.sh admin` adds R3: the Traefik service in `kube-system` has `externalTrafficPolicy: Local`.
- `verify-staging.sh deployer` adds R1 (the five headers on `GET /`) and one limit check, `021 R7`. It submits the sign-in form the way a browser without JavaScript does: it reads the form's hidden fields from `GET /login` and posts them back to `/login` with `curl`, with an unknown email and a password. Each submission sends a different `X-Real-Ip` and `X-Forwarded-For`. The check passes when a response shows R9's text within 11 submissions, and fails otherwise. If Traefik trusted either header, every submission would get a fresh bucket and the text would never appear. The check spends only the sign-in bucket, so no other check depends on running before or after it, and a deploy restarts the API, so the bucket starts full. Exact numbers, sign-up and R6 are proven by Go tests with a fake clock, not on staging.
- R3's behaviour is proven by hand once: right after a deploy's check has emptied the runner's sign-in bucket, Art signs in from a browser on another network, and it works. The result goes in section 11.

### 6.6 Rollout

PR 1 changes only how Traefik sees addresses, and the headers. Art runs `bootstrap.sh` on the server to apply the `HelmChartConfig`, then confirms R3. PR 2 adds the limits once R3 holds, so a shared address can never lock every visitor out.

## 7. Alternatives and trade-offs

| Option | Pros | Cons | Decision |
| --- | --- | --- | --- |
| Limit in the Go API (chosen) vs a Traefik `rateLimit` on `POST /login` and `/signup` | API: every route to the action is counted; the message shows inside the form, with or without JavaScript | API: application code, and a refused attempt still costs one Next.js request | API. A Traefik path rule is bypassed by sending the action ID to any other page (6.2) |
| Limit in the Go API (chosen) vs a Traefik limit on every `POST` with a `Next-Action` header | Traefik: no app code | Misses forms posted before JavaScript loads (action ID in the body), and checkout, cancel and sign-out would share the bucket | API |
| Limit in the Go API (chosen) vs a counter in the Next.js server | Next.js: no API change | A second place that must agree with the API, and the API stays open to anything else in the cluster | API, where the Argon2id cost is |
| Fail closed on a missing `X-Real-Ip` (chosen) vs no limit without it | Closed: dropping the header can't buy an unlimited bucket | Local development shares one bucket per developer | Closed; tests that need many sign-ins set their own address or build the router without limits |
| Per address (chosen) vs per account email | Per address stops floods of new accounts and guessing across many emails | Visitors behind one NAT share a bucket | Per address. A per-email lockout lets anyone lock a victim out; spec 017 can add one with care |
| `externalTrafficPolicy: Local` (chosen) vs PROXY protocol vs `hostNetwork` Traefik | `Local`: one setting, no change to Traefik's entry points | Traffic only reaches pods on the node it arrived at | `Local`; with one node there is nowhere else to go |
| `frame-ancestors` only (chosen) vs a full CSP | Can't break any page | Scripts aren't restricted | `frame-ancestors`. Next.js's inline scripts need nonces, a larger change for 017 |

## 8. Test plan

| Requirement | How it is proven | Test name or measurement | Fails when |
| --- | --- | --- | --- |
| R1 | Infra check after every deploy | `021 R1: security headers are set` | A header is missing or has another value |
| R2 | Existing infra checks | `007 R13: HSTS header is set`, `007 R15: noindex header is set`, `007 R6: live commit header matches the deployed SHA` | The headers middleware is replaced instead of extended |
| R3 | Admin infra check, and Art's sign-in recorded in section 11 | `021 R3: Traefik keeps the client address` | The service stays `Cluster`, so every visitor shares one bucket |
| R4 | Go unit tests with a fake clock | `TestAuthLimit_R4_SignInBurstThenOnePerMinute`, `TestAuthLimit_R4_RefusedBeforeBodyIsRead` | The 11th request is served, a token comes back sooner than a minute, `Retry-After` is missing, or the handler (and Argon2id) runs on a refusal |
| R4, R5 | Contract test | `contract_test.go` `429` cases for `logIn` and `signUp` | The `429` body or header differs from `api/openapi.yaml` |
| R5 | Go unit test with a fake clock | `TestAuthLimit_R5_SignUpBurstThenOnePer12Minutes` | The 6th sign-up is served, or a token comes back sooner than 12 minutes |
| R6 | Go unit test | `TestAuthLimit_R6_BucketsAreSeparate` | Sign-in and sign-up share a bucket, two keys share one, or `GET /auth/me` or `POST /auth/logout` is counted or refused |
| R7 | Go unit test | `TestAuthLimit_R7_KeyFromRealIP` (valid IPv4, IPv4-mapped IPv6, IPv6 in one `/64`, missing, repeated and malformed header) | The key ignores `X-Real-Ip`, reads `X-Forwarded-For`, puts two IPv4-mapped clients in one bucket, or a missing header gives no limit |
| R7 | Web unit test (Vitest, fake `fetch`) | `'021 R7: sign-in and sign-up pass on X-Real-Ip only'` | The address is missing from the two calls, sent on other calls, or taken from `X-Forwarded-For` |
| R7 | Infra check after every deploy | `021 R7: spoofed forwarding headers don't escape the sign-in limit` | Traefik trusts a client's `X-Real-Ip` or `X-Forwarded-For`, or the limit isn't live on staging |
| R8 | Playwright against the real stack: the test sends its own `X-Real-Ip`, as Traefik would, reroutes the form's action `POST` from `/login` to `/`, and reads R9's text in the action's response | `'021 R8: the sign-in action sent to another page is still limited'` | The 11th sign-in through `/` is not refused, or a second address is refused too (the address was lost on the way) |
| R8, R9 | Playwright against the real stack with JavaScript off | `'021 R8: forms posted before JavaScript loads are limited'` | The 11th no-JS sign-in is not refused, or the refusal isn't shown in the form |
| R9 | Playwright against the fake API (it answers `429`) | `'021 R9: a refused sign-in shows the message in the form'`, `'021 R9: a refused sign-up shows the message in the form'` | The message is missing, the page shows an error screen, the email is lost or the password kept |
| R10 | Go unit test with a fake clock | `TestAuthLimit_R10_ForgetsRefilledKeys` (moves the fake clock past 5 minutes of full bucket, then calls `Allow` for another key to run the sweep) | The key is still held after that call |

Every stack test gets its own `X-Real-Ip` by default: a fixture in `e2e/helpers.ts`, used by `e2e/stack.spec.ts` in place of Playwright's own `test`, sets a unique address per test with `extraHTTPHeaders`. A new stack test can't forget it, so stack tests never share the Next.js server's fallback bucket with each other. The R8 tests finish their 11 attempts within a few seconds, far inside one refill.

## 9. Tasks

- [x] PR 1: `deploy/cluster/traefik-config.yaml` and its kustomization line; the five headers; `verify-staging.sh` checks for R1 and R3; runbook line for re-running `bootstrap.sh` (R1 to R3).
- [x] PR 2: `api/internal/ratelimit`, the middleware and its wiring in `cmd/api`; the OpenAPI change and contract cases; `X-Real-Ip` in `account-actions.ts` and `client.ts`; the `rate_limited` outcome and R9's message; the Go, Vitest and Playwright tests; the `021 R7` staging check (R4 to R10).

## 10. Risks and open questions

- **Buckets reset when the API restarts,** including on every deploy. An attacker gets a fresh burst per deploy at most. Accepted for staging; spec 017 can move the buckets to Redis.
- **Next.js changes how it forwards actions.** The limit doesn't depend on it: whichever route runs the action, the action calls the API. The R8 stack test fails if a forwarded action loses the visitor's address.
- **A k3s upgrade and the `HelmChartConfig`.** k3s keeps the config across upgrades. If a future k3s replaces ServiceLB, the admin check (R3) fails, so nothing changes silently.

No [BLOCKING] questions.

**Before review** ([prevention rules](../../CONTRIBUTING.md#prevention-rules) P9, P10, P11):

- [x] P9: sections 1 to 10 are under 4,000 words outside code blocks, and each fact is written once.
- [x] P10: every row of the section 8 test plan says when its test fails. The implementation PRs break the code once per new test.
- [x] P11: Go tests each build their own limiter and clock; a shared fixture gives every stack test its own `X-Real-Ip`; the one staging check spends only the sign-in bucket, which a deploy has just reset, so nothing depends on order (6.5, section 8).

## 11. Outcome (filled in when Done)

Shipped on 2026-12-23 in two planned PRs and one fix: [#147](https://github.com/artaro/roomlock/pull/147) (the five headers, and Traefik keeping the visitor's address), [#148](https://github.com/artaro/roomlock/pull/148) (the limits, the `429` and the form message) and [#149](https://github.com/artaro/roomlock/pull/149) (the web image back on Node 22). One requirement changed: R10 now names the call that forgets a key (Changelog).

**Results on staging**

- **R1, R2, R7 (every deploy):** the deploy of #149 passed all checks, including `021 R1: security headers are set` and `021 R7: spoofed forwarding headers don't escape the sign-in limit`.
- **R3 (Art's runs on the server):** `verify-staging.sh admin` passed all 9 checks after #147 and again after #148, including `021 R3: Traefik keeps the client address`.
- **R3 (by hand, two networks, 2026-12-23):** Art signed in with a wrong password on a computer until it showed "Too many attempts from your network", then tried once on a phone on mobile data. The phone showed "Email or password is wrong", so the two networks have separate limits.

The exact limits (R4 to R6, R10) are proven with a fake clock in Go tests. In #148, 28 deliberate breaks of the code each made a test or check fail.

**What surprised us**

- **The staging check failed on its first deploy, and it was right.** A wrong password showed "Something went wrong on our side" instead of "Email or password is wrong". The web image had moved to Node 25 on 2026-12-19 (#119), while CI kept testing Node 22 from `.nvmrc`. On Node 25, `fetch` inside the Next.js server throws when a `POST` is answered with `401`. We didn't trace which part of Next.js or Node causes it.
- **Green CI said nothing about that upgrade.** CI builds the image but runs its tests on its own Node, so #119 was green. A unit test now fails when `web/Dockerfile` and `web/.nvmrc` name different versions.

**Reviews ([ADR 0008](../adr/0008-two-reviews-at-most.md)):** one review for each of the three PRs. They found 1 nit, and no blocker or should-fix.

**What we would do differently:** test a wrong password on staging from spec 011 on. Every deploy checked that pages load, and none checked that a form gives the right answer. For spec 017: the buckets are in one API process's memory, so a second replica needs a shared store first.

## 12. Interview notes

In [`docs/learn/021-sign-in-limits-and-security-headers.md`](../learn/021-sign-in-limits-and-security-headers.md), written when the spec is Done.

## 13. Further reading

In [`docs/learn/021-sign-in-limits-and-security-headers.md`](../learn/021-sign-in-limits-and-security-headers.md).

## Changelog

- 2026-12-19: Draft created, from the project review's finding that staging is public with sign-in, sign-up and checkout but no rate limits or framing protection. Spec 017 keeps production limits.
- 2026-12-19: After review (#118): the limits move from a Traefik path rule to the Go API, because Next.js runs a Server Action sent to any page (blocker). The retry screen becomes a message inside the form, which also works before JavaScript loads. The staging limit check spends only the sign-in bucket and has its own pass rule for spoofed headers; exact numbers move to Go tests. The `IngressRoute` and its deployer permission are gone, so R8 to R10 have new meanings.
- 2026-12-19: After the second review (#118): IPv4-mapped addresses are unmapped before keying (R7), R10 says the sweep runs on the next call, and a shared fixture gives every stack test its own address. Status set to Approved.
- 2026-12-23: While building PR 2: R10 says which call forgets a key. Each limiter sweeps its own keys, at most once a minute, as section 6.2 already designed; "the next call to either limiter" promised more than that.
- 2026-12-23: Done. Section 11 and the interview notes are filled in.
- 2026-12-30: R1 points to 017 R19, which replaces the policy.
- 2026-12-30: R7 points to 016 R6, which passes the address on with one more call.
