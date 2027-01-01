# 017: Production release

| | |
| --- | --- |
| Status | Implementing |
| Depends on | 007, 008, 012, 013, 014, 015, 016, 021 |
| Implementation PRs | [#192](https://github.com/artaro/roomlock/pull/192), [#193](https://github.com/artaro/roomlock/pull/193), [#205](https://github.com/artaro/roomlock/pull/205), [#211](https://github.com/artaro/roomlock/pull/211), [#214](https://github.com/artaro/roomlock/pull/214) |

## 1. Summary

**Goal:** open Roomlock to the public at `roomlock.dev`, as a site that can be released, rolled back and restored without improvising.

**Ships:**

- Production beside staging, with its own data, secrets and network rules (R1 to R6).
- Releases: a version tag, automatic checks, Art's approval, and a rollback in one step (R7 to R12).
- An encrypted backup every hour, restored once before it counts, and a restore script (R13 to R15).
- Alerts on Discord, and a check from outside the server (R16, R17).
- A limit on pages per address, a policy against injected scripts, and consent before the experiment cookie (R18 to R24).

**Not in this spec:** a second copy of any service, load tests (018), and deleting your own account (section 4).

**At a glance**

- **Key decision:** Production shares staging's server, in a separate namespace. A second server would survive staging's failures but costs about €6 a month. Every script takes the environment as an argument, and backups live with another provider, so production can move later.
- **Result:** Filled in when the spec is Done.
- **Read first:** 6.3 A release.

## 2. Why

Staging is the only public Roomlock. Every merge goes live, and nobody decides that a version is good. Nothing is backed up. An alert is a red row on a dashboard. One injection bug could run a script on the checkout page. And spec 016 gives visitors an ID without asking.

## 3. Concepts

In [`docs/learn/017-production-release.md`](../learn/017-production-release.md): promoting instead of rebuilding, why a rollback can fail on the database, a backup is a restore, script nonces, and asking before counting.

## 4. Scope

**In scope**

- `deploy/`, the GitHub workflows, a daily job, and `docs/runbooks/production.md`.
- Web and API: the script policy, consent and the demo notice, on staging too.

**Out of scope**

- **Deleting your own account.** The site asks for a made-up email instead (R5). Proposed for BACKLOG.md's "Not yet scheduled".
- **Things that earlier specs left to 017, decided no:**

| Left by | Item | Why not |
| --- | --- | --- |
| 012, 013 | Passwords for Redis and Redpanda | R3 decides who can connect |
| 007, 013, 021 | Managed database, Terraform, Argo CD, public API host, a second replica with limits in Redis | Not worth it for one server |
| 007, 021 | Cloudflare in front | It would read every password |
| 008, 021 | Turnstile, locking accounts | 021's limits hold, and a lock lets anybody lock out someone else |
| 004, 006, 020 | JSON `404`s, `404` status codes, photos on a CDN | Nobody needs them yet: the API isn't public, and R5 keeps search engines out |

## 5. Requirements

"The tag" is the version being released, and "live" is the one that production serves. Texts in quotes are exact.

**The environment**

| ID | Requirement |
| --- | --- |
| R1 | Production SHALL run in the namespace `roomlock-production` at `https://roomlock.dev`, from the same `deploy/base` as staging, with its own database, broker, cache, monitoring, secrets and deploy credential. Neither environment's deploy credential SHALL work in the other, or be able to receive requests for the other's host. |
| R2 | `bootstrap.sh <environment>` SHALL prepare a server for either environment or both. A second run SHALL change nothing. Secrets that Art enters (6.8) SHALL NOT be shown. |
| R3 | In both environments, a pod SHALL accept only the connections in 6.2's table, and none from the other environment. A Job that needs Postgres SHALL first wait up to 60 seconds until it can connect. |
| R4 | A new command, `/daily`, SHALL run in both environments at 03:30 Bangkok time. It SHALL add every missing night from today (UTC) to 90 days ahead, priced as the seed prices it, and change no existing night. In production nothing SHALL reset or reseed data, and the application's database role SHALL NOT be a superuser. |
| R5 | Every page SHALL end with "Roomlock is a portfolio demo. The hotels are invented, and no real money moves." and a link to `/privacy`. The sign-up form SHALL say "Use a made-up email. We never send real ones." Both environments SHALL stay `noindex`. |
| R6 | Production's memory limits SHALL add up to at most 3,712 MiB without Jobs, and the node SHALL use at most 8,192 MiB of its 12 GB (014 R20 allowed 5,632). When the node runs out, staging's pods SHALL be stopped first. |

**Releases**

| ID | Requirement |
| --- | --- |
| R7 | WHEN a tag that starts with `v` is pushed, THE release workflow SHALL run from `main` and check, before it asks Art: the tag is `vX.Y.Z` without leading zeros; its commit is on `main`; that commit was deployed to staging and passed the checks there; it contains the live commit; and R10. WHEN one fails, IT SHALL stop, say which one and change nothing. |
| R8 | No workflow SHALL get production's credential until Art approves that run on GitHub. Only a run on `main` SHALL be able to ask, also for administrators. Nobody SHALL be able to move or delete a `v*` tag. |
| R9 | After the approval, THE workflow SHALL back up, migrate, roll out and smoke-test as in 6.3, with the images that CI built for that commit, and then create a GitHub Release if there is none. A failure before the rollout SHALL leave live serving (a failed migration: 007 R7). A later one SHALL bring live back (007 R9). |
| R10 | THE workflow SHALL run the Go tests of the older of the two versions, tag and live, against the newer one's database schema, and refuse the release when one fails. |
| R11 | WHEN Art starts the workflow by hand on a tag older than live, IT SHALL roll back: the same approval and checks, except that live contains the tag, then that version's manifests and images, without backup, migration or seed. On any other tag, IT SHALL release it as a push does. |
| R12 | Only one production deploy SHALL run at a time. WHEN live has changed between the checks and the approval, THE deploy SHALL stop and change nothing. |

**Backups**

| ID | Requirement |
| --- | --- |
| R13 | Every hour, and before every migration, production SHALL dump its database, restore the dump into an empty Postgres, check it (6.4), encrypt it, and store it with another provider than the server's. WHEN a step fails, nothing SHALL be stored. |
| R14 | The key that opens the backups SHALL NOT be on the server or on GitHub. The server's storage credential SHALL NOT be able to change or delete a backup during its first 30 days. Backups SHALL be deleted after 31 days. |
| R15 | `restore.sh` SHALL replace production's database with a chosen backup. The live one SHALL stay untouched until the backup is completely restored beside it, and be kept for 7 days under another name. IDs that visitors withdrew SHALL NOT come back. Measured as in 6.4, the site SHALL be back within 10 minutes. |

**Alerts**

| ID | Requirement |
| --- | --- |
| R16 | WHEN one of 014's alerts fires or ends in production, a message SHALL reach Discord within 2 minutes. Two are new: `BackupStale`, when the last good backup is over 2 hours old, and `DailyStale`, when `/daily` last worked over 26 hours ago, also if it never did. Staging's pods and certificate SHALL cause none. Once a day, a message SHALL say that alerting works. |
| R17 | Every 15 minutes, a GitHub workflow SHALL check from outside that home, search and a hotel page work, and that the certificate is trusted for 14 more days. After three failed tries in 2 minutes the run SHALL fail, and GitHub emails Art. |

**Limits and scripts**

| ID | Requirement |
| --- | --- |
| R18 | In both environments, Traefik SHALL allow each address 100 requests at once and 10 a second after that, not counting `/_next/static/` and `/photos/`. Above it, IT SHALL answer `429` with `Retry-After` and 021 R1's headers, except the policy that R19 moves, without asking the web app. |
| R19 | Every page SHALL have exactly one `Content-Security-Policy` header, the one in 6.5, with a new random nonce for each response. Files SHALL have `default-src 'none'; frame-ancestors 'none'`, and an unknown file SHALL be a plain `404` with the same policy. The one exception is Next.js's `400` for a path it can't decode, such as `/photos/%FF`. No page state that the Playwright tests visit SHALL violate the policy. |
| R20 | THE web server SHALL choose the trace ID of each page request itself. Each request SHALL leave exactly one trace, and static files and Kubernetes's probes none. |

**Consent**

| ID | Requirement |
| --- | --- |
| R21 | THE web app SHALL make, read or send a visitor ID (016 R1, R2, R5, R7) only for a request whose cookie `roomlock_consent` is `allow`. |
| R22 | WHEN a visitor hasn't chosen yet and 016 R1 would give them an ID, THE page SHALL show 6.6's banner between the header and the content, with "Allow" and "No thanks" in the same size and style. The choice SHALL last 180 days, work without JavaScript, and lead back to the same page. Nothing else SHALL depend on it. |
| R23 | `/privacy` SHALL say what Roomlock stores and for how long, show the visitor's choice, and let them change it. WHEN they turn it off, or press "No thanks" with an ID, THE web app SHALL first store the choice, then unlink the ID (R24), then delete its cookie. While an ID is left, `/privacy` SHALL say so and offer to remove it. |
| R24 | `DELETE /experiments/visitor` SHALL replace the visitor's ID in every exposure and visitor booking with one new random ID, and remove it from their bookings. `/daily` SHALL do the same for every ID first seen over 180 days ago. Neither SHALL change any number that 015 R11 to R14 report. |
| R25 | 011 R20 and R21 SHALL hold for the banner and `/privacy`, and every page SHALL keep its First Load JS limit. |

### Edge cases and failure modes

**The tag**

- **`v1.2`, `v1.2.3-rc1`, `v01.2.3`, `vnext`:** refused, by the first check in R7's order. A tag without `v` starts nothing.
- **The live tag, or another one on its commit:** released again.
- **A commit that staging skipped,** because several merges landed together: refused. Tag the last one.
- **The first release:** nothing is live, so R10, the backup and the rollback are skipped. The next release repairs a failed one.
- **The backup before a release fails:** the release stops. A rollback needs no backup.
- **GitHub's runner dies in the middle of a deploy:** the next run asks the site what is live (6.3).

**Backups and jobs**

- **`restore.sh` with an unknown name, a wrong key or a broken file:** it stops before it touches anything. Run twice, it keeps both old databases.
- **`/daily` runs twice, or after a pause:** it adds what is missing. When one of its steps fails, the others still run, and the job counts as failed.

**Consent**

- **`roomlock_consent` empty, repeated, or any other value:** no choice yet, so no ID.
- **`X-Visitor-Id` missing, repeated or malformed on the `DELETE`:** `400`, as in 015 R3. An unknown ID: `204`, like a known one.
- **A booking or exposure on its way while the ID is unlinked:** it may keep the old ID until `/daily` unlinks it.

### Assumptions

- 016 is Done before PR 5, and nothing is released to production before that.
- One page view sends 2 or 3 requests that R18 counts (measured on four pages), so 100 are more than 30 page views.
- Traefik sees the visitor's real address, over IPv4 only (021 R3).

**Before review** ([prevention rules](../../CONTRIBUTING.md#prevention-rules) P2, P4):

- [x] P2: the tag, the backup's name, the cookies and the header, with the order of checks.
- [x] P4: 6.4 has the restore's data and conditions.

## 6. Design

### 6.1 One base, two environments

`deploy/overlays/production` stands beside `overlays/staging`. `deploy.sh`, `verify.sh`, the Jobs and the bootstrap take the environment's name. The differences:

| | Staging | Production |
| --- | --- | --- |
| Data | Reseeded every night (007 R20) | Seeded once if empty, then kept |
| Database role | Superuser, as today | `roomlock` only owns its database. The application never gets the superuser's password |
| StatefulSets | As today | `podManagementPolicy: Parallel`, so a corrected release replaces a pod that never became ready (P14). Staging's can't be changed |
| Memory (R6) | As today | Requests equal limits, and a `PriorityClass` made by the bootstrap. Kubernetes first stops pods that use more than they requested, then lower priorities |
| Only here | `reseed` | `backup`, Alertmanager (64 MiB limit; it used 12), `rules-production.yaml` |

**One Traefik, two hosts.** Traefik merges all namespaces' routes, and the longest path wins, so a merge to `main` could have sent `roomlock.dev/login` to staging. The bootstrap writes each namespace's host on it and adds a `ValidatingAdmissionPolicy` that no deploy credential can change:

```
Ingress   every rule and TLS host is the namespace's own; no default backend; paths match ^/[A-Za-z0-9/._-]*$;
          annotations only from a list: cert-manager's cluster-issuer, Traefik's router.middlewares,
          and the two that kubectl and cert-manager's temporary Ingress add
Service   no externalIPs, and not of type LoadBalancer
```

It refused 12 ways around this, such as a wildcard, or a second name in the certificate. cert-manager's temporary Ingress and Service still passed.

**The nights in `/daily`.** The seed can't add them: its room counts depend on `-days`. A new night copies the room type's latest total and follows the seed's weekend prices:

```sql
INSERT INTO inventory (room_type_id, night, total, held, booked, price)
SELECT rt.id, d.night, t.total, 0, 0,
       round(rt.base_price * CASE WHEN extract(isodow FROM d.night) IN (5, 6) THEN 1.2 ELSE 1 END, 2)
FROM room_types rt
CROSS JOIN LATERAL (SELECT total FROM inventory i
                    WHERE i.room_type_id = rt.id ORDER BY night DESC LIMIT 1) t
CROSS JOIN (SELECT (now() AT TIME ZONE 'UTC')::date + g AS night FROM generate_series(0, 90) g) d
ON CONFLICT (room_type_id, night) DO NOTHING
```

**P1.** On the default seed, with the last two days removed:

```
rows added                         3,056   (1,528 room types × 2 nights)
nights still missing                   0
prices that differ from the seed's     0   (of 139,048)
time                               1.1 s
```

**Did it run?** Migration `000009` adds `job_runs (job TEXT PRIMARY KEY, last_success_at TIMESTAMPTZ NOT NULL)` with a row for `backup` and one for `daily`, both set to the time of the migration. So a job that never ran goes stale too. Each job updates its row last, and the worker exports them as `roomlock_job_last_success_timestamp_seconds{name}`.

### 6.2 Who may connect

A `NetworkPolicy` in `deploy/base` refuses everything, and one per row allows:

| To | From |
| --- | --- |
| `web` 3000 | Traefik |
| cert-manager's temporary pods, 8089 | Traefik |
| `api` 8080 | `web` |
| `postgres` 5432 | `api`, `worker`, and Jobs with the label `db: "true"` |
| `redis` 6379 | `api` |
| `redpanda` 9092 | `api`, `worker` |
| `tempo` 4318 and 3200 | `web`, `api` and `worker`; Grafana |
| Metrics: `api` and `worker` 9464, `redpanda` 9644 | Prometheus |
| `prometheus` 9090 | Grafana |
| `alertmanager` 9093 | Prometheus |

On k3s v1.34.13 this held, and health probes and `verify.sh` still worked.

**The trap.** k3s adds a new pod to the rules a moment after it starts. **20 of 20 allowed Jobs were refused at first, for 0.3 to 0.7 seconds.** The migration Job never retries (007 R7), so every deploy would have failed. So an init container repeats `pg_isready` first (R3).

### 6.3 A release

```mermaid
flowchart TD
    T["git push origin v1.4.0"] --> C["Checks: name, on main, passed on staging, contains live"]
    C --> O["Older version's tests on the newer schema"]
    O --> A{"Art approves on GitHub"}
    A --> B[Backup] --> M[Migrate] --> R[Roll out] --> S[Smoke test] --> G[GitHub Release]
    R -- not ready in 4 min --> K[Live version back]
    S -- fails for 3 min --> K
```

- **The tools come from `main`, and what they deploy from the tag.** A pushed tag only starts `release.yml` on `main`, with the tag as input. So a tag on an unmerged commit can't bring its own checks, and a rollback uses today's scripts and skip list with the old manifests and Jobs. The smoke test and `verify.sh` are the deployed version's own, because expected texts change.
- **Passed on staging:** in an attempt of `ci.yml`'s push run on `main` for that commit, the staging job's step that runs `verify.sh` succeeded. A green job isn't enough, because a skipped deploy is green too (007 R11). Any workflow could set a commit status.
- **Live** is the commit in the site's own `X-Roomlock-Commit` header (007 R6). If the site doesn't answer, it is the commit with the newest status `production/live`, which each successful deploy sets. After the approval, `deploy.sh` reads it again in the same way (R12), and gets the value for the rollback.

**Why R10 exists.** During a rollout, and after a rollback, the older code runs on the newer schema. Production skips commits, so one release can hold both "stop using the column" and "drop the column", each safe alone on staging.

The workflow migrates an empty database with the newer version's migrations, and runs the older one's `go test ./...` there, without `TestMigration_*` and 012 R19's broker test. In the prototype they passed on a real migration and a nullable column, and failed on a new `NOT NULL` column without a default, and on a dropped column that the old code reads. Tests that create their own database, as `cmd/api`'s do, take the migrations from `TEST_MIGRATIONS_DIR`, which the workflow points at the newer version's.

When R10 fails, release the commit in between first. When a test fails for a harmless reason, a PR adds its name and the reason to `deploy/release-skip-tests.txt`.

**Why a rollback skips the migration.** The older image fails on a number that it doesn't know. R10 has shown that it works on the newest migrated version's schema, which the status `production/schema` names. `deploy.sh` stops when the database's own number disagrees.

**On GitHub,** Art sets up the environment `production`, with Art as required reviewer, `main` only and no bypass for administrators, and a rule that protects `v*` tags. `verify.sh` checks both around each release.

### 6.4 Backup and restore

The `backup` CronJob runs at minute 17 of each hour, in a new image: `postgres:17-alpine` with [`age`](https://github.com/FiloSottile/age) and `rclone`. A release makes a Job from the same CronJob and waits for it.

1. `pg_dump -Fc`.
2. Start an empty Postgres in the pod, reachable only through a file socket, and `pg_restore --exit-on-error` into it.
3. Check there: the migration version equals the live one, it isn't dirty, and there are hotels.
4. Encrypt for Art's public key, and upload as `production/2026-12-30T02-07-13Z.dump.age` to Cloudflare R2.
5. Update `job_runs`.

The default seed took 1.6 s within 256 MiB. With 20,000 more accounts, 31 days take 1.4 GB of R2's free 10 GB. **A dump cut in half passed `pg_restore --list`, and only the restore refused it.**

**Who can destroy them?** Not someone who takes over the server: an [R2 bucket lock](https://developers.cloudflare.com/r2/buckets/bucket-locks/) refuses that for 30 days, whoever asks. And they can't read them. A lifecycle rule deletes them after 31.

**`restore.sh <ssh-target> [name]`** runs from Art's computer over SSH, and uses the newest backup by default:

1. Download it on the server, decrypt it, and restore it into `roomlock_restore`. The private key only goes through a pipe. Unlink every visitor ID in it, of any age (6.6), because some may have been withdrawn since. Stop every running experiment in it, because returning visitors would count twice. Delete every session, or a signed-out cookie would work again. Run the live version's migrations if the backup's schema is older. **With `--check`, stop here, print the counts and drop it.**
2. Pause the CronJobs, stop `web`, `api` and `worker`, and close the other connections.
3. In one transaction, rename `roomlock` to `roomlock_before_<time>`, and `roomlock_restore` to `roomlock`.
4. Start everything again and smoke-test.

`/daily` drops a `roomlock_before_<time>` after 7 days.

A failed step is named, and running the script again is safe.

Redpanda and Redis aren't backed up. Unpublished events are in the dump's outbox table, and cached search pages live for 60 seconds.

**P4, for R15.** On production before go-live, with 20,000 accounts added to the seed: the time from the start of `restore.sh` until the smoke test passes, once, without a warm-up.

### 6.5 Pages: scripts, limits and traces

`web/src/middleware.ts` is one middleware for this spec and 016. It runs for everything except `/_next/static/`, `/photos/` and `/favicon.ico`, and sets on both the request and the response:

```
default-src 'self'; script-src 'self' 'nonce-<random>' 'strict-dynamic';
style-src 'self' 'unsafe-inline'; img-src 'self' data:; object-src 'none';
base-uri 'none'; form-action 'self'; frame-ancestors 'none'
```

Next.js puts the nonce on its own scripts. An injected script has none, so the browser refuses it. **In the prototype, all 321 Playwright tests passed with 0 violations, and an injected `<img onerror>` was blocked.**

- **Styles stay `'unsafe-inline'`,** because the components set `style` attributes.
- **Every page is rendered per request,** because a page built in advance has no nonce. The root layout calls `await connection()`, for `/design` and the not-found page.
- **The header moves out of Traefik,** whose `contentSecurityPolicy` would replace the app's.
- **Everything else is closed.** For an unknown photo, Next.js would render the not-found page, without a nonce or R18's limit, so a route handler answers there in plain text. `next.config.ts` gives each response that skips the middleware a policy that allows nothing. Traefik resolves `/photos/../login` before it picks a route.
- **`next dev` uses `eval`,** so `script-src` has `'unsafe-eval'` in development only.

**One trace (R20).** Next.js gives the middleware a trace beside the page's, which is why 016 runs it only without a cookie. Now it writes a new random `traceparent` on each request, and `tracing.ts` records nothing without a parent. It also drops a visitor's `traceparent` first, or the middleware's own trace would use it. The probe's `/?probe` gets none. Next.js shows it to the middleware as `?probe=`, so both spellings count.

**The limit.** Two Ingress routes share the host: `/_next/static/` and `/photos/` without the limit, the rest with it. `headers` comes first, or a `429` has no security headers. Of 130 quick requests, 20 got a `429`. 018's load tests have to go around Traefik.

### 6.6 Consent

The banner, on `/search` and under `/hotels/`:

> **Can we count your visit?** We test designs. If you allow it, we keep a random ID in a cookie for 180 days, and note which design you saw and whether you booked. The site works the same either way. Privacy
>
> [Allow] [No thanks]

Its form posts to `/consent`, which refuses other sites by their `Origin` and sets `roomlock_consent` (`allow` or `no`; `Path=/`, `HttpOnly`, `SameSite=Lax`, 180 days, `Secure` as in 016 R1). With "Allow", the ID comes with the page it leads back to. The banner doesn't float, or it could hide the price that 016 R4 counts as seen.

`/privacy` shows one of these, with its button:

| Consent | Visitor ID cookie | Text | Button |
| --- | --- | --- | --- |
| `allow` | Any | "Your visits count in our design tests." | "Stop counting my visits" |
| Not `allow` | None | "Your visits don't count in our design tests." | "Count my visits" |
| Not `allow` | Present | "Your visits don't count, but our records still have your ID." | "Remove my ID" |

It also lists what is kept: the account, its bookings and mailbox until the site closes, the session cookie for 7 days, the visitor ID for 180, backups for 31, a database that a restore replaced for 7, and addresses only in memory. It says that an unlinked record keeps its time, which the whole database could tie to a booking's.

**Unlinking (R24).** Deleting the rows would change final results (015 R12). So they stay, under a random ID that nobody has: a version 8 UUID, while a visitor's is version 4, so `/daily` can tell them apart. A record being saved at that moment can keep the old ID, until `/daily` replaces it:

```sql
CREATE TEMP TABLE old ON COMMIT DROP AS
SELECT visitor_id, overlay(gen_random_uuid()::text PLACING '8' FROM 15 FOR 1)::uuid AS unlinked_id
FROM (SELECT visitor_id, exposed_at AS seen FROM experiment_exposures
      UNION ALL SELECT visitor_id, occurred_at FROM visitor_bookings) s
WHERE substr(visitor_id::text, 15, 1) = '4'
GROUP BY visitor_id HAVING min(seen) < now() - interval '180 days';

UPDATE experiment_exposures e SET visitor_id = o.unlinked_id FROM old o WHERE e.visitor_id = o.visitor_id;
UPDATE visitor_bookings b SET visitor_id = o.unlinked_id, event_id = gen_random_uuid()
FROM old o WHERE b.visitor_id = o.visitor_id;
UPDATE bookings SET visitor_id = NULL
WHERE visitor_id IS NOT NULL
  AND (created_at < now() - interval '180 days' OR visitor_id IN (SELECT visitor_id FROM old));
```

`event_id` changes too, because the outbox maps it to a booking for 7 days. An event that is delivered again finds no visitor on its booking, so it adds nothing. The cookie isn't renewed (016 R1), so an ID first seen 180 days ago is in no browser.

**The order of the sample.** 015 R12 puts visitors of the same second in the order of their IDs, so a new ID could change who is in the sample. Migration `000010` numbers them in today's order, and 015's query then sorts by `exposed_at, arrival`:

```sql
ALTER TABLE experiment_exposures ADD COLUMN arrival BIGINT;
UPDATE experiment_exposures e SET arrival = o.n
FROM (SELECT experiment_id, visitor_id, row_number() OVER (ORDER BY exposed_at, visitor_id) AS n
      FROM experiment_exposures) o
WHERE (e.experiment_id, e.visitor_id) = (o.experiment_id, o.visitor_id);
ALTER TABLE experiment_exposures ALTER COLUMN arrival SET NOT NULL;
ALTER TABLE experiment_exposures ALTER COLUMN arrival ADD GENERATED BY DEFAULT AS IDENTITY;
SELECT setval(pg_get_serial_sequence('experiment_exposures', 'arrival'), coalesce(max(arrival), 0) + 1, false)
FROM experiment_exposures;
```

**P1.** 100 experiments of 2,000 visitors in 800 seconds, all unlinked; then two experiments with 91,000 and 9,100 exposures and 10,111 bookings. Visitors and bookers per variant, before and after `/daily` and one withdrawal:

```
experiments whose sample's booked count changed, of 100
  unlinked, sorted by visitor ID     10
  the migration itself                0
  unlinked, sorted by arrival         0

experiment  variant    visitors  booked | after: visitors  booked  unlinked
1           control       45500    5055 |           45500    5055      2400
1           treatment     45500    5056 |           45500    5056      2400
2           control        9100       0 |            9100       0       480
IDs over 180 days old after /daily: 0. Time: 180 ms for /daily, under 1 ms for one visitor.
```

**P3.** No new column can be `NULL`, and the `204` has no body.

### 6.7 Alerts and the outside check

Alertmanager (`prom/alertmanager:v0.34.1`) runs only in production. It groups by alert name and repeats after 12 hours.

Only R17's workflow notices a dead server. GitHub may start scheduled runs late, and stops them after 60 days without a commit. The schedule starts when the repository variable `PRODUCTION_LIVE` is `true`.

### 6.8 Going live

The runbook's checklist. Every step is Art's:

1. Point `roomlock.dev` at the server.
2. Create the R2 bucket with the lock, the lifecycle rule and its own credential.
3. Make the `age` key pair on Art's computer. Store the private key in a password manager and one other place.
4. Create the Discord webhook, and set up GitHub (6.3).
5. Run `bootstrap.sh production`, which asks for the secrets, and give its deploy credential to GitHub.
6. Release `v0.1.0`, then `v0.1.1`. Roll back, and release `v0.1.1` again by hand.
7. Run `restore.sh --check`, then a full `restore.sh` (R15).
8. Fire a test alert. Start the outside check with a wrong address, and see GitHub's email arrive.
9. Set `PRODUCTION_LIVE` and release `v1.0.0`.

## 7. Alternatives and trade-offs

| Option | Pros | Cons | Decision |
| --- | --- | --- | --- |
| Older tests on the newer schema (chosen) vs down migrations | A down migration needs no rule about old code | It deletes the data written since, in the worst moment | Older tests |
| Hourly dump (chosen) vs point-in-time recovery | Recovery to the second | More parts and more storage | Dump. An hour of a demo's bookings is a fair loss |
| Cloudflare R2 (chosen) vs Oracle's storage | No new account | One closed account would take the server and its backups | R2 |
| Opt-in (chosen) vs opt-out | Opt-out counts more visitors | The ID isn't needed to book a room, and many privacy laws then ask first | Opt-in. Experiments take longer, and describe only visitors who agreed |

## 8. Test plan

"k3s" is a throwaway cluster in Docker, as in 014. `deploy/test-cluster.sh` runs those rows, in CI when `deploy/` changes.

| Requirement | How it is proven | Test name or measurement | Fails when |
| --- | --- | --- | --- |
| R1 | k3s, as each deployer: the other namespace, 6.1's 12 ways, changing the policy; cert-manager's Ingress and Service | `check "017 R1: own host only"` | Staging can take a page of production, or no certificate is issued |
| R1 | The rendered production overlay | `check "017 R1: no staging names"` | A namespace or host is hard-coded |
| R2 | k3s: the bootstrap for both, twice; its output | `check "017 R2: bootstrap twice"` | The second run replaces a password, or a secret is shown |
| R2 | k3s: a deploy without the host policy, then the bootstrap again | `check "017 R2: deploy needs the bootstrap"` | The deploy runs |
| R3 | k3s: each row of 6.2 from an allowed pod, another pod, and the other namespace | `check "017 R3: listed connections only"` | A policy is missing or too wide |
| R3 | k3s: 20 migration Jobs in a row | `check "017 R3: jobs wait"` | The init container is missing |
| R4 | Seeded database: 2 days removed, all present, a night with bookings, a changed total, midnight UTC; run twice | `TestDaily_R4_AddsMissingNights` | An existing night changes, a price differs from the seed's, or the date is local |
| R4 | The production overlay has no `reseed`; the role's rights | `check "017 R4: never reset"` | The base still has the job, or the role is a superuser |
| R5 | Every page state, and the sign-up form | `'017 R5: demo notice'`, 007 R15's check | A page has a layout without the notice |
| R6 | `verify.sh admin` on the server; the rendered overlay's requests and priority | `check "017 R6: memory budget"` | The limits grew, or a production pod can use more than it reserved |
| R7 | The check script against a small Git repository and a fake GitHub API: each check failing alone, and two at once; an unmerged tag that changes the workflow; a skipped deploy | `check "017 R7: refused tags"` | A bad tag reaches the approval, or the wrong reason is shown |
| R8 | GitHub's settings, read before and after each release | `check "017 R8: approved tags only"` | The reviewer, the branch or tag rule, or the bypass setting changed |
| R9 | k3s: a release, a failing backup, a failing migration, then an older one, 007's two drills, a failing smoke test | `check "017 R9: a failed release"` | The order is wrong, or live doesn't come back |
| R10 | 6.3's four schemas, and a renamed column that only `cmd/api`'s own database would show | `check "017 R10: old code, new schema"` | The tests run on the older schema, or are skipped without a database |
| R11 | k3s: release A, then B with a migration, back to A, then B again | `check "017 R11: back and forward"` | The rollback runs the migration and fails |
| R12 | k3s: live changes after the checks; a deploy killed halfway | `check "017 R12: live changed"` | An outdated run goes back in time, or a killed deploy blocks every later one |
| R13 | Fake storage: a good run, a cut dump, no hotels, a dirty schema, a refused upload | `check "017 R13: restorable only"` | A bad dump is stored, or a failed run updates `job_runs` |
| R14 | The real bucket, before go-live: delete and overwrite with the server's credential. k3s: a bucket without a lock fails that check | `check "017 R14: locked backups"` | The lock is missing or shorter |
| R15 | k3s: an older backup under traffic, a wrong key, a cut file, an older schema, a visitor who withdrew since, a running experiment; `/daily` after 6 and 8 days | `check "017 R15: restore"` | The live database changes too early, the old one is lost or stays forever, the ID is back, or the experiment still runs |
| R15 | 6.4, on production | Section 11 | It takes over 10 minutes |
| R16 | `promtool`: each rule, a job that never ran, staging's series. k3s: an alert and its end at a fake Discord | `rules-production-test.yaml`, `check "017 R16: Discord"` | A missing row counts as healthy, or a staging pod alerts Art |
| R17 | The script against a page that fails once or always, and a certificate with 13 days | `check "017 R17: outside check"` | One slow answer sends an email, or a dead page doesn't |
| R18 | Traefik on k3s: 130 quick requests to a page, 130 to a photo, a second address | `check "017 R18: page limit"` | Files count, visitors share a bucket, or the `429` lacks the headers |
| R19 | The whole Playwright suite fails on any violation; two loads have two nonces; an injected script | `'017 R19: injected scripts do not run'`, `'017 R19: one policy per response'` | A page is static, or Traefik replaces the header |
| R19 | Known and unknown files; a Server Action sent to them | `'017 R19: files run nothing'` | An unknown photo renders a page |
| R20 | 014's fake trace receiver: a page, one with a visitor's `traceparent`, a file, the probe | `'017 R20: one trace per page'` | The middleware's extra trace is back, or a visitor chooses the ID |
| R21 | Each value of the consent cookie with a valid ID, on 016's three paths | `'017 R21: no ID without consent'` | One of the three readers skips the check |
| R22 | Both choices, with and without JavaScript, from another origin, as a bot; the buttons' size | `'017 R22: ask before counting'` | "No thanks" is harder to press, the banner returns, or it leads to another site |
| R23 | Each row of 6.6's table; "No thanks" with an ID; the API failing, then working | `'017 R23: change your mind'` | The ID's cookie is deleted while its records remain |
| R24 | HTTP: known, unknown, malformed and repeated IDs; a booking event delivered again | `TestUnlink_R24_Visitor` | A row keeps the ID, or the event brings it back |
| R24 | 015's results before and after, with several visitors in the second that fills the sample; 179, 180 and 181 days; run twice; `sim-` experiments | `TestDaily_R24_ResultsStay` | A count changes, or old rows get a new ID every day |
| R25 | The banner, and 6.6's three states | `'017 R25: no axe violations'`, `check_first_load_js.py` | A state isn't accessible, or `/search` is over 170 kB |

**Isolation (P11).** R7, R8 and R10 run in `deploy/test-release.sh`, R18 in `deploy/test-page-limit.sh`. `deploy/test-cluster.sh` makes its own cluster and runs its checks in the order above, because later ones need a release to be live. Go tests that touch every row (`TestDaily_*`) create their own database. The Playwright tests set their own cookies. On production, `verify.sh` only stores one small file (`bucket`).

## 9. Tasks

- [x] PR 1: two environments: scripts, overlay, network policies, `/daily` with the nights (R1 to R4, R6). Art runs the bootstrap for staging before it merges, because the deploy credential needs a new right.
- [x] PR 2: the release workflow, the checks, the older version's tests, rollback (R7 to R12). CONTRIBUTING.md's Environments section says that only Art approves a production deploy.
- [x] PR 3: backup, restore, alerts and the outside check, with the runbook (R13 to R17).
- [x] PR 4: the middleware, the policy and the limit (R18 to R20). 021 R1 and 014 R10 get a pointer here.
- [x] PR 5: consent, `/privacy`, unlinking and the notice (R5, R21 to R25), after 016. 015 R12 and 016 R1 get a pointer here.
- [ ] Art goes live with 6.8, and the Done PR fills in section 11.

## 10. Risks and open questions

- **One server.** If it dies, both environments are down until Art sets up another, on top of R15's 10 minutes.
- **Losing the private key loses every backup.** 6.8 asks for two copies, and `--check` proves that the key works.
- **Claude's threads use Art's GitHub account.** One could approve a release. The rule in PR 2 forbids it, and GitHub logs each approval.
- **Staging can set cookies for `roomlock.dev`,** because it is a subdomain. A bug there could sign production's visitors out (008).

No [BLOCKING] questions.

**Before review** ([prevention rules](../../CONTRIBUTING.md#prevention-rules) P9, P10, P11):

- [x] P9: each fact is written once. Over the 4,000-word target: releases, backups and consent must be ready together.
- [x] P10: every row says when its test fails. The implementation PRs break the code once per new test.
- [x] P11: see "Isolation" in section 8.

## 11. Outcome (filled in when Done)

What shipped, measured results, what surprised us, and what we would do differently.

## 12. Interview notes

In [`docs/learn/017-production-release.md`](../learn/017-production-release.md), written when the spec is Done.

## 13. Further reading

In [`docs/learn/017-production-release.md`](../learn/017-production-release.md).

## Changelog

- 2026-12-30: Draft created and opened for review.
- 2026-12-30: Art chose a public production site beside staging, Cloudflare R2 for backups and Discord for alerts.
- 2026-12-30: Review 1 fixed: each namespace keeps to its own host (R1), release tools from `main` (R7, R8), the sample's order survives unlinking (R24), withdrawn IDs stay gone after a restore (R15), and a closed policy for files (R19).
- 2026-12-30: Review 2 was clean. Its 4 nits are fixed: the smoke test comes from the deployed version and staging's result from CI's run (6.3), `restore.sh` stops running experiments (6.4), and R19 names its exception. Approved.
- 2026-12-30: PR 4 was built before PRs 1 to 3, because it needs nothing from them. No requirement changed. 6.5: the web server drops a visitor's `traceparent` before the middleware, whose own trace would otherwise use it. R18's check has its own script (section 8).
- 2026-12-30: PR 4, review 1 (1 blocker, 1 should-fix, 1 nit). No requirement changed. With a middleware, Next.js keeps a copy of each request's body, so `next.config.ts` limits it to 32 kB (011 R17). Only `/?probe` goes untraced, not every page with that query.
- 2026-12-30: PR 1 (#192). No requirement changed. The bootstrap also needs the server's SSH address and an email: `bootstrap.sh staging|production|both <ssh-target> <email>`. It makes a `PriorityClass` for each environment, so that the same Job templates serve both. Production's database role is created at every start of Postgres, not only the first, so a first start that broke off repairs itself (P14). The review found that cert-manager's annotations could give staging a certificate for production's host: 6.1 now lists the allowed annotations, and a deploy stops at once when the policy is missing. 6.2's row for `alertmanager` and the metric for `job_runs` come with the alerts, in PR 3.
- 2026-12-30: PR 2 (#205). No requirement changed, and five things are stricter than 6.3 said. (1) After a rollback, or a release that failed after its migration, the database is newer than the live version. So each release writes the status `production/schema` just before it migrates, R10 tests against that version, R12 compares it too, and any version older than it is deployed without a migration. (2) The settings of R8 are also checked before the approval, because GitHub creates a missing environment without protection. (3) A failed release goes back to the live version's own manifests, not only its images, on staging too. (4) When the new version's Postgres doesn't start, the live one comes back. (5) The status is written before the migration, which may then fail. So a Job first asks the database for its migration number, and the release stops when that number and the status disagree, or when a migration broke off. So a rollback can't repair a Postgres that is down: PR 3's production runbook says how to restore its manifest by hand. Until PR 3 adds the `backup` job, a second release stops at its backup.
- 2026-12-30: PR 3 (#211). No requirement changed. (1) `restore.sh` migrates an older backup beside the live database, before the site stops, so a failing migration harms nobody. (2) It takes the server's SSH address, and `--list` shows the backups. (3) Alertmanager drops staging's alerts, so its own tool tests that, not `promtool`. (4) `verify.sh production bucket` makes R14's check. It can't see how long the lock lasts, so the runbook asks Art to look. (5) A restore also resets the times in `job_runs`, or old ones would alert at once. (6) The scripts accept both kinds of `age` keys: since version 1.4, `age-keygen` makes post-quantum ones.
- 2026-12-31: PR 5 (#214). No requirement changed. The banner's form posts to the route `/consent` instead of a Server Action (6.6): with JavaScript, Next.js 15.5 sometimes received the action's result without showing it, and the banner stayed (15 of 120 tries on the hotel page, 0 of 120 now). The route checks the `Origin` itself, and leads back only to a page that shows the banner, otherwise to `/privacy`. Smaller points: `/privacy` says when an unlinking failed; one press unlinks at most 5 IDs, because a normal browser has one, and with more the cookie stays; Next.js's own not-found page has no header, so it has no banner; and no ID is made on the request with which Next.js follows a Server Action's redirect, because it drops that answer's cookies. Unlinking 5,091 of 100,000 exposures took 115 ms, and the results' p95 with the new order was 235 ms (015 R19 allows 500), both on a local database. Section 10 no longer lists the time on staging without a banner, which this PR ends.
- 2027-01-01: PR 5, review 1 was clean. Its 2 nits are fixed: more IDs than one press removes count as a failure, and 6.6 names the records that can keep the old ID.
