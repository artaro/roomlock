# 021: Sign-in limits and security headers on staging

| | |
| --- | --- |
| Status | In review |
| Depends on | 007, 008, 011 |
| Implementation PRs | (filled in later) |

## 1. Summary

Staging is public, and anyone can send sign-in and sign-up requests as fast as they like. This spec limits both per client address at Traefik, makes Traefik see each visitor's real address so that the limit is per visitor and not shared by everyone, and adds the browser security headers that every page should send. It pulls this part of spec 017 forward, because the booking pages are already live.

**At a glance**

- **Key decision:** Limit at Traefik, with its token-bucket `rateLimit` middleware on `POST /login` and `POST /signup` only, instead of a counter in the Next.js server or the Go API. A refused attempt then costs no Node.js or Argon2id work and needs no new application code; the price is that a refused attempt shows the page's retry screen, not a message inside the form.
- **Result:** Filled in when the spec is Done.
- **Read first:** 6.2 Rate limits.

## 2. Why

- **Sign-in is the most expensive request on staging.** Every attempt runs Argon2id at 19 MiB, and a login takes about 30 ms of CPU (008 R16) on a VM with 2 cores. Spec 008 caps concurrent hashes at 4 (R3), so a flood doesn't crash the API, but it queues every real visitor's sign-in behind it.
- **Accounts are free to create.** Spec 009 caps each user at 5 active holds (R15), but a script that signs up 100 accounts can hold 500 rooms. The spec 009 review found this (`docs/review-log.md`, #78, `other: security`).
- **Pages can be framed and sniffed.** Without `X-Frame-Options` or `frame-ancestors`, another site can load the checkout page in an invisible frame and trick a click on "Pay" (clickjacking). Without `nosniff`, a browser may guess a response's type.
- **Traefik doesn't see visitors' addresses yet.** k3s exposes Traefik through ServiceLB with `externalTrafficPolicy: Cluster`, which replaces the client's address with a cluster address on the way in. A per-address limit would then put every visitor in one bucket, so one script would lock everybody out.

## 3. Concepts

In [`docs/learn/021-sign-in-limits-and-security-headers.md`](../learn/021-sign-in-limits-and-security-headers.md): token buckets, how a client's address is lost behind a Kubernetes load balancer, and what each security header stops.

## 4. Scope

**In scope**

- Traefik keeps the client's address (a k3s `HelmChartConfig`, applied by `bootstrap.sh`).
- Five security headers added to the existing `headers` middleware.
- Two `rateLimit` middlewares and an `IngressRoute` that sends `POST /login` and `POST /signup` through them.
- A retry screen for the sign-in and sign-up pages.
- Staging checks in `deploy/verify-staging.sh`, and the deployer's Role extended to `IngressRoute`s.

**Out of scope**

- Production, a full Content-Security-Policy for scripts (it needs per-request nonces with Next.js), per-account lockouts and limits for every page: spec 017.
- Limits on holds and bookings: holds are already capped at 5 active per user (009 R15), and a booking needs a hold.
- CAPTCHA or email verification.

## 5. Requirements

| ID | Requirement |
| --- | --- |
| R1 | WHEN staging answers any HTTPS request, including a 429 from R4 or R5, THE response SHALL carry `X-Frame-Options: DENY`, `X-Content-Type-Options: nosniff`, `Referrer-Policy: strict-origin-when-cross-origin`, `Permissions-Policy: camera=(), microphone=(), geolocation=()` and `Content-Security-Policy: frame-ancestors 'none'`. |
| R2 | WHEN R1's headers are added, THE existing `Strict-Transport-Security`, `X-Robots-Tag` and `X-Roomlock-Commit` headers SHALL keep their values (007 R6, R13, R15). |
| R3 | WHEN a request reaches Traefik on staging, THE address Traefik uses as the client SHALL be the visitor's public address, not a node or cluster address. |
| R4 | WHEN one client address sends `POST /login` (any query string), THE system SHALL forward up to 10 in a burst and then 1 per minute, and SHALL answer the others with `429` without forwarding them to the web app. |
| R5 | WHEN one client address sends `POST /signup` (any query string), THE system SHALL forward up to 5 in a burst and then 1 per 12 minutes, and SHALL answer the others with `429` without forwarding them. |
| R6 | WHEN a client address has used up its sign-in bucket, THE system SHALL still forward its `POST /signup` requests within R5's limit, and other addresses' requests within their own limits. |
| R7 | WHEN a client sends its own `X-Forwarded-For` or `X-Real-Ip` header, THE limits SHALL count the request under the address Traefik sees, whatever the header says. |
| R8 | WHEN a client address has used up its sign-in bucket, THE system SHALL still answer `GET /login`, `GET /signup` and every other page normally. Only `POST` to those two paths counts. |
| R9 | WHEN a sign-in or sign-up submission fails without an answer from the form's action (a `429` from R4 or R5, or any other failed request), THE page SHALL show the heading "We couldn't do that just now", the text "If you tried several times in a row, wait a minute before trying again.", and a "Try again" button that shows the form again. No stack trace or error digest is shown. |
| R10 | WHEN the deploy applies R4 to R8, THE deployer SHALL need only `get`, `list`, `watch`, `create`, `update` and `patch` on `ingressroutes.traefik.io` in its own namespace, added by `bootstrap.sh` as the cluster admin; 007 R16's other permissions SHALL stay as they are. |

### Edge cases and failure modes

- **Repeated:** the 11th `POST /login` in a burst gets `429`; one minute later, one more is forwarded (R4). The bucket counts every `POST`, whether the sign-in succeeds or not.
- **Empty, malformed or oversized body, or no `Next-Action` header:** counted like any other `POST`, because Traefik counts before Next.js reads anything. Next.js then answers as it does today, with its 16 kB limit on an action's body (`next.config.ts`).
- **Boundary:** the 10th `POST /login` of a burst is forwarded, the 11th refused. For sign-up, the 5th is forwarded and the 6th refused.
- **Order of checks:** on port 80, the existing redirect to HTTPS (007 R13) comes first; on HTTPS, the headers middleware wraps the limit, so a `429` carries R1's headers.
- **Other paths and methods:** `/login/` with a trailing slash, `PUT /login` and `POST /trips` aren't matched and pass as today. Next.js answers them as it does now.
- **A shared address:** visitors behind one NAT, such as an office or a mobile carrier, share a bucket. Accepted: 10 sign-ins in a burst is far above one person's need.
- **Spoofed headers:** ignored by the limit (R7), and Traefik doesn't trust them by default either.
- **Traefik restarts:** its buckets are in memory and start full again. Accepted for staging (section 10).

**Before review** ([prevention rules](../../CONTRIBUTING.md#prevention-rules) P2, P4):

- [x] P2: repeated, empty, malformed, too long and boundary requests are listed above, with the order of checks.
- [x] P4: no performance requirement. The two middlewares run in memory inside Traefik.

### Assumptions

- Staging runs one Traefik replica (the k3s default), so one bucket per address exists.
- The VM reaches the internet through Oracle Cloud's 1:1 NAT, and k3s runs without `node-external-ip` (`bootstrap.sh` sets only `--tls-san`). With that setup, k3s documents `externalTrafficPolicy: Local` as the way to keep the client's address.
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

`deploy/cluster/kustomization.yaml` lists it. With `Local`, ServiceLB forwards a connection only to a Traefik pod on the node it arrived at, so it has no reason to rewrite the source address. On a one-node cluster that pod always exists.

### 6.2 Rate limits (R4 to R8)

Traefik's `rateLimit` is a token bucket per source: `burst` tokens to start with, refilled at `average` per `period`. With no `sourceCriterion`, the source is the request's remote address, which is what R7 needs: no header can change it.

```yaml
# deploy/base/ingress.yaml (added)
apiVersion: traefik.io/v1alpha1
kind: Middleware
metadata:
  name: limit-sign-in
spec:
  rateLimit:
    average: 1
    period: 1m
    burst: 10
---
apiVersion: traefik.io/v1alpha1
kind: Middleware
metadata:
  name: limit-sign-up
spec:
  rateLimit:
    average: 1
    period: 12m
    burst: 5
---
apiVersion: traefik.io/v1alpha1
kind: IngressRoute
metadata:
  name: web-auth-posts
spec:
  entryPoints: [websecure]
  routes:
    - match: Method(`POST`) && Path(`/login`)
      kind: Rule
      priority: 1000
      middlewares: [{ name: headers }, { name: limit-sign-in }]
      services: [{ name: web, port: 3000 }]
    - match: Method(`POST`) && Path(`/signup`)
      kind: Rule
      priority: 1000
      middlewares: [{ name: headers }, { name: limit-sign-up }]
      services: [{ name: web, port: 3000 }]
  tls:
    secretName: web-tls
```

- **Why an `IngressRoute`:** a Kubernetes `Ingress` can't match a method. Matching the whole `/login` path would also count `GET`s, including the prefetch Next.js may send for the header's "Sign in" link on every page, so browsing alone would use up the bucket (R8).
- **Why `priority: 1000`:** Traefik ranks routes by the length of their rule by default, and the existing `Ingress` rule (`Host(…) && PathPrefix(/)`) is longer, so it would win.
- **No `Host()` in the match:** staging serves one host, and the host is filled into the `Ingress` by a kustomize replacement that can't reach inside a rule string. The `tls` block uses the same certificate as the `Ingress`.
- **Sign-up refills slower** because a new account is worth more to an attacker than a sign-in attempt (section 2).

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

### 6.4 Retry screen (R9)

A refused `POST` never reaches the form's Server Action, so `useActionState` in `AuthForm` (011) receives a failed request, and React passes the error to the nearest error boundary. Two new boundaries, `web/src/app/login/error.tsx` and `web/src/app/signup/error.tsx`, render one shared client component, `AuthRetry` in `web/src/components/roomlock/`, with R9's text and a "Try again" button that calls the boundary's `reset()`. The page can't tell a `429` from another failure, so the copy covers both.

### 6.5 Deploy and checks (R10, test plan)

- `deploy/cluster/deployer.yaml`: the `traefik.io` rule lists `ingressroutes` next to `middlewares`. `deployer_scope` in `verify-staging.sh` adds `patch ingressroutes.traefik.io` to what it must allow.
- `verify-staging.sh deployer` runs after every deploy from the GitHub runner, and checks R1, R4 to R8 and R10 (section 8). The burst checks send `POST`s with an empty body until a `429` arrives, at most 11 for sign-in and 6 for sign-up. They stop at the first `429` and don't require that it is exactly the 11th, because a runner that deployed a few minutes earlier from the same address may start with a partly used bucket. The exact numbers are checked by reading the two middlewares' `burst`, `average` and `period` with `kubectl`.
- `verify-staging.sh admin` adds R3: the Traefik service in `kube-system` has `externalTrafficPolicy: Local`.
- R3's behaviour is proven by hand once: right after a deploy's check has used up the runner's sign-in bucket, Art signs in from a browser on another network, and it works. The result goes in section 11.

### 6.6 Rollout

PR 1 changes only how Traefik sees addresses, and the headers. Art runs `bootstrap.sh` on the server to apply the `HelmChartConfig`, then confirms R3. PR 2 adds the limits once R3 holds, so a shared bucket can never lock every visitor out.

## 7. Alternatives and trade-offs

| Option | Pros | Cons | Decision |
| --- | --- | --- | --- |
| Limit in Traefik (chosen) vs a counter in the Next.js Server Action vs in the Go API | Traefik: no app code, a refused request costs nothing behind it. App: an inline form message | App: a new counter, a trusted client-IP header to read and test, and every refused attempt still runs Node.js | Traefik. Staging needs protection more than a polished refusal |
| `POST`-only `IngressRoute` (chosen) vs the whole path in the `Ingress` | Only real attempts count | One CRD object besides the `Ingress` | `IngressRoute`; link prefetches would spend the bucket otherwise (R8) |
| Per address (chosen) vs per account email | Per address stops floods of new accounts and guessing across many emails | Visitors behind one NAT share a bucket | Per address. A per-email lockout lets anyone lock a victim out; spec 017 can add one with care |
| `externalTrafficPolicy: Local` (chosen) vs PROXY protocol vs `hostNetwork` Traefik | `Local`: one setting, no change to Traefik's entry points | Traffic only reaches pods on the node it arrived at | `Local`; with one node there is nowhere else to go |
| `frame-ancestors` only (chosen) vs a full CSP | Can't break any page | Scripts aren't restricted | `frame-ancestors`. Next.js's inline scripts need nonces, a larger change for 017 |

## 8. Test plan

| Requirement | How it is proven | Test name or measurement | Fails when |
| --- | --- | --- | --- |
| R1 | Infra check after every deploy | `021 R1: security headers are set` | A header is missing or has another value, on a page or on a 429 |
| R2 | Existing infra checks | `007 R13: HSTS header is set`, `007 R15: noindex header is set`, `007 R6: live commit header matches the deployed SHA` | The headers middleware is replaced instead of extended |
| R3 | Admin infra check, and Art's sign-in recorded in section 11 | `021 R3: Traefik keeps the client address` | The service stays `Cluster`, so every visitor shares one bucket |
| R4 | Infra checks after every deploy | `021 R4: sign-in limit is 10, then 1 per minute`, `021 R4: too many sign-in POSTs are refused` | The middleware's numbers change, or `POST /login` doesn't go through the limit |
| R5 | Infra checks after every deploy | `021 R5: sign-up limit is 5, then 1 per 12 minutes`, `021 R5: too many sign-up POSTs are refused` | The middleware's numbers change, or `POST /signup` doesn't go through the limit |
| R6 | Infra check after every deploy | `021 R6: sign-up still works when sign-in is spent` | The two paths share one middleware or bucket |
| R7 | Infra check after every deploy | `021 R7: forwarding headers don't change the count` (the R4 burst sends a different `X-Forwarded-For` and `X-Real-Ip` on every `POST`) | The limit groups requests by a header the client controls |
| R8 | Infra check after every deploy | `021 R8: pages still load when sign-in is spent` | The limit matches `GET`s or the whole path |
| R9 | Playwright against the fake API (the test answers the form's `POST` with 429) | `021 R9: a refused sign-in shows the retry screen`, `021 R9: a refused sign-up shows the retry screen` | A refused request reaches the global error page, a blank page or a stack trace, or "Try again" doesn't bring the form back |
| R10 | Infra check after every deploy | `021 R10: deployer can manage IngressRoutes and nothing more` | The deployer gains a permission outside its namespace or beyond `ingressroutes` |

## 9. Tasks

- [ ] PR 1: `deploy/cluster/traefik-config.yaml` and its kustomization line; the five headers; `verify-staging.sh` checks for R1 and R3; runbook line for re-running `bootstrap.sh` (R1 to R3).
- [ ] PR 2: the two middlewares and the `IngressRoute`; the deployer Role and `deployer_scope`; `AuthRetry` and the two `error.tsx` files with their Playwright tests; `verify-staging.sh` checks for R4 to R8 and R10 (R4 to R10).

## 10. Risks and open questions

- **Buckets reset when Traefik restarts.** An attacker who could restart Traefik has bigger options. Accepted for staging.
- **Each deploy spends the runner's buckets.** The checks use up the GitHub runner's sign-in and sign-up buckets for a few minutes. Nobody signs in from a runner, so nothing is lost.
- **A k3s upgrade and the `HelmChartConfig`.** k3s keeps the config across upgrades. If a future k3s replaces ServiceLB, the admin check (R3) fails, so nothing changes silently.

No [BLOCKING] questions.

## 11. Outcome (filled in when Done)

What shipped, measured results, what surprised us, and what we would do differently.

## 12. Interview notes

In [`docs/learn/021-sign-in-limits-and-security-headers.md`](../learn/021-sign-in-limits-and-security-headers.md), written when the spec is Done.

## 13. Further reading

In [`docs/learn/021-sign-in-limits-and-security-headers.md`](../learn/021-sign-in-limits-and-security-headers.md).

## Changelog

- 2026-12-19: Draft created, from the project review's finding that staging is public with sign-in, sign-up and checkout but no rate limits or framing protection. Spec 017 keeps production limits.
