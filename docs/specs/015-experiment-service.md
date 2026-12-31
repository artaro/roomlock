# 015: Experiment service

| | |
| --- | --- |
| Status | Done |
| Depends on | 008, 010, 012, 014 |
| Implementation PRs | [#182](https://github.com/artaro/roomlock/pull/182), [#184](https://github.com/artaro/roomlock/pull/184), [#186](https://github.com/artaro/roomlock/pull/186), [#195](https://github.com/artaro/roomlock/pull/195) |

## 1. Summary

**Goal:** let an admin run an A/B test on Roomlock and get one answer that can be trusted, including "we can't tell".

**Ships:**

- A visitor always gets the same variant, computed from a hash (R2, R3).
- The API records who saw an experiment, and the worker records which of those visitors booked (R4 to R6).
- An admin creates, lists and stops experiments through the API, and learns up front how many visitors each needs (R7 to R10).
- One result per experiment, with a significance test and a check of the split (R11 to R15).
- A command that runs a simulated experiment with a known effect, always labelled as simulated (R16, R17).

**Not in this spec:** any page or cookie. Spec 016 adds the admin screens and the first experiment on the site (section 4).

**At a glance**

- **Key decision:** The API gives no rates and no verdict until the planned number of visitors has had time to book, and the verdict then stays the same. The alternative, a live p-value, is wrong far more often than it says: in our simulation, looking 20 times found a "significant" difference in 25% of experiments where nothing differed, instead of 5%.
- **Result:** over 10,000 simulated experiments each, 5.03% found a difference that wasn't there, and 80.07% found a real one. Two runs on staging gave the expected answers (section 11).
- **Read first:** 6.4 The result.

## 2. Why

Spec 016 will change how prices are shown. Without an experiment, we can't tell whether a change in bookings came from the new design or from chance.

Three mistakes make A/B results wrong while they still look precise. The prototype measured each one, over 8,000 to 20,000 simulated experiments with a 10% booking rate:

| Mistake | What happened |
| --- | --- |
| Looking at the p-value 20 times and stopping at the first one under 0.05 | 25% false alarms, not 5% |
| Hashing the visitor without the experiment's name | Every visitor in one experiment's treatment is in every other's too, so two experiments can't be told apart |
| Losing 10% of one variant's visitors to a bug | The test still gives an answer. A check of the split catches 93% of such cases |

**Roomlock has no real visitors.** Finding a rise from 10% to 12% takes 7,682 visitors, which is two years at 10 a day. So a real experiment here will honestly say `collecting`. The method is shown to work with simulated visitors, and R16 and R17 keep those apart from real ones.

## 3. Concepts

In [`docs/learn/015-experiment-service.md`](../learn/015-experiment-service.md): randomizing by visitor, hashing for assignment, exposure, p-values, sample size and power, peeking, and sample ratio mismatch.

## 4. Scope

**In scope**

- Migration `000008`, and `api/internal/experiment`: assignment, planning, statistics and storage.
- Six endpoints: two for the web app, four for admins.
- `POST /bookings` stores the visitor's ID; a third consumer in the worker.
- `cmd/simulate`, a runbook section, and the new consumer group in 014's lag alert.

**Out of scope**

- **Spec 016:** the visitor cookie, the admin screens and the price experiment. It must also:
  - record an exposure only after the visitor has seen the variant;
  - show the control and record nothing when the assignment call fails;
  - keep bots out, and limit how often one address can record exposures;
  - label simulated results on the screen;
  - take its headline from the verdict, and call the result borderline when the interval disagrees (6.4).
- More than two variants, targeting (by city or device), and changing a running experiment.
- Feature flags and gradual rollout, which [ADR 0002](../adr/0002-trunk-based-development.md) expected from here. Nothing needs them yet.
- Metrics other than "booked": revenue, cancellations, clicks.
- Consent and deleting a visitor's data: spec 017, before production.

## 5. Requirements

"Visitor ID" means a lowercase version 4 UUID, sent in the `X-Visitor-Id` header. "Running" means not stopped. Times are cut to the second, as in 010.

| ID | Requirement |
| --- | --- |
| R1 | Migration `000008` SHALL make the changes in 6.1. `seed -reset` SHALL leave experiments, exposures and visitors' bookings unchanged, because staging runs it every night. |
| R2 | THE variant SHALL depend only on the experiment's key, its `treatmentPercent` and the visitor ID, as in 6.2. Over 1,000,000 random visitors, treatment's share SHALL be within 0.2 percentage points of `treatmentPercent`, and of the visitors in one experiment's treatment, 50% ± 0.3 points SHALL be in the treatment of a second 50% experiment. |
| R3 | `GET /experiments/assignments` SHALL return the visitor's variant for every running experiment, sorted by the key's bytes, and `[]` when none runs. It SHALL write nothing. |
| R4 | `POST /experiments/{key}/exposures` SHALL store the visitor's variant and the time, and answer `204`. Only the first exposure counts: a repeat, or 50 at once, SHALL also answer `204` and leave one unchanged row. For an unknown key it SHALL answer `404`, and for a stopped experiment `409 experiment_stopped`, storing nothing, also when the visitor is already recorded. Since [016](016-experiments-in-the-product.md) R6, an address that sends too many gets `429` before any of this. |
| R5 | `POST /bookings` SHALL store the visitor ID with a new booking, also when the reconciler confirms it later. A missing, repeated or malformed `X-Visitor-Id` SHALL be stored as `NULL`, and SHALL never change the response. A replay (010 R7) SHALL keep the first request's visitor. |
| R6 | THE worker's new `experiments` consumer SHALL store one row in `visitor_bookings` for each `booking.confirmed` event whose booking has a visitor, and nothing for any other event. 012's R10 and R13 (retries, duplicates, unreadable messages) SHALL hold for it. |
| R7 | `POST /admin/experiments` SHALL check its body as in 6.3, store the experiment as running and answer `201`. WHEN the key was ever used, IT SHALL answer `409 conflict`. No endpoint SHALL change an experiment other than by stopping it. |
| R8 | THE planned number of visitors per variant SHALL be the smallest that finds a rise of `minimumEffectBps` with 80% power at a 5% two-sided level, and at least enough for 10 expected bookings and 10 expected non-bookings (6.4). It SHALL be stored at creation. |
| R9 | `GET /admin/experiments` SHALL list every experiment, the last created first (`id` descending). `POST /admin/experiments/{key}/stop` SHALL stop one and return it. Stopping it again SHALL return it unchanged. |
| R10 | THE four admin endpoints SHALL answer `401` without a session and `403` for a guest, before any other check. |
| R11 | `GET /admin/experiments/{key}/results` SHALL return the verdict `collecting` until R12's time has come, with the number of visitors per variant, and the number who booked for both variants together. No field SHALL show how many booked in one variant. WHEN the experiment was stopped before that time, THE verdict SHALL be `stopped_early`, for good. |
| R12 | THE sample SHALL be each variant's first planned visitors, by time of exposure and then visitor ID (since 017 R24, the order in which they arrived). A visitor "booked" when a booking was confirmed within 7 days from their exposure. THE verdict SHALL appear 7 days and 1 hour after the sample's last exposure, and later exposures, bookings and calls SHALL NOT change it or any number, with two exceptions: `visitors` keeps counting exposures until the stop, and an event can reach the worker more than an hour late. |
| R13 | THE verdict SHALL come from a two-proportion z-test on the sample: `treatment_better` or `treatment_worse` when p < 0.05, else `no_clear_difference`. It SHALL come with each variant's visitors, bookers and rate, the difference with its 95% interval, and the p-value, equal to `statsmodels` 0.15.0 to 9 decimal places (functions in 6.4). |
| R14 | WHEN the numbers of visitors per variant, up to the sample's last exposure, differ from `treatmentPercent` with p < 0.001 in a chi-square test, THE verdict SHALL be `invalid_split`, with no rates. |
| R15 | Over 10,000 simulated experiments (10% booking rate, 2-point minimum effect, equal split, fixed seed), 4% to 6% SHALL find a difference when there is none, and 78% to 82% SHALL be `treatment_better` when the true rates are 10% and 12%. |
| R16 | `simulate` SHALL create one stopped experiment, with invented visitors who book at two rates given on the command line, assigned and evaluated by the same code as real ones. The same flags, key included, SHALL give the same counts. WHEN the key is taken, a flag is invalid or the plan is over 100,000 visitors in total, both variants together, IT SHALL change nothing and exit with status 1. |
| R17 | Keys that start with `sim-` SHALL be for `simulate` only: `POST /admin/experiments` SHALL refuse them, and `simulate` SHALL refuse any other. Every response with an experiment SHALL carry `simulated`, true exactly for those keys. |
| R18 | No log line, span, metric or event SHALL contain a visitor ID, and no endpoint SHALL return one. |
| R19 | Measured as in 6.6, p95 SHALL be under 10 ms for the assignments and for an exposure, and under 500 ms for the results of an experiment with 100,000 exposures. |
| R20 | THIS spec SHALL add no pod and raise no memory limit, so 014 R20's 3,584 MiB still holds. 014's `ConsumerLagging` SHALL also fire for `roomlock-experiments`, including when that group never committed, and the worker's `/healthz` SHALL cover the new consumer. |

### Edge cases and failure modes

- **`X-Visitor-Id` on the experiment endpoints:** missing, empty, repeated, uppercase or malformed gives `400`.
- **Order of checks:** exposures check the visitor ID, the key's format (`400`), that the experiment exists (`404`), and that it runs (`409`). Admin endpoints check the session, the role, the key's format or the body (6.3), then existence. As for 010's release, a body on an endpoint that needs none is ignored.
- **An exposure while an admin stops the experiment** is stored or refused. If it is stored with a later time than the stop, the result leaves it out.
- **A visitor books before the exposure,** or 7 days or more after it: not counted. In the same second as the exposure: counted. Two bookings count once.
- **A booking cancelled later** still counts as booked.
- **One person on two devices** is two visitors. This makes a real difference look smaller, never larger.
- **No visitors, or nobody booked:** 6.4 says what is `null`.
- **Postgres is down:** `500`, as everywhere. 016 then shows the control.
- **Redpanda is down:** bookings wait in the outbox (012 R8). An outage of over an hour that overlaps the end of an experiment can change a verdict already shown. `ConsumerLagging` and `OutboxStuck` warn within minutes.
- **The nightly reseed** deletes bookings. A booking whose event wasn't consumed yet is then not counted. This is staging only, and normally under a second of bookings.
- **During the deploy,** an old API pod stores no visitor, so its bookings don't count.
- **The new consumer group** starts with up to 7 days of old events. Their bookings have no visitor, so it stores nothing. A group commits no offset for a partition whose old events are all deleted, so `ConsumerLagging` can fire for it from the first deploy until each partition gets one new booking event. This is a false alarm that ends by itself.

### Assumptions

- Only the web app can reach the API (007 R14). A visitor can still invent IDs, choose a variant and spoil an experiment, but gains nothing by it.
- Experiments are few and made by hand, so the list needs no pages.

**Before review** ([prevention rules](../../CONTRIBUTING.md#prevention-rules) P2, P4):

- [x] P2: the header, the key, the body (6.3), and the order of checks, above.
- [x] P4: 6.6 names the requests, data, counts and warm-up. R2 and R15 state their own.

## 6. Design

```mermaid
flowchart LR
    W[Web app, spec 016] -->|assignments, exposures| A[API]
    W -->|"POST /bookings + visitor ID"| A
    A --> P[(Postgres)]
    A -->|outbox, as today| R[Redpanda]
    R --> E[Worker: experiments]
    E -->|visitor_bookings| P
    Admin -->|create, stop, results| A
```

### 6.1 Data (`000008_experiments`)

```sql
CREATE TABLE experiments (
    id                 BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    key                TEXT NOT NULL UNIQUE CHECK (key ~ '^[a-z][a-z0-9-]{2,49}$'),
    description        TEXT NOT NULL CHECK (char_length(description) BETWEEN 1 AND 200),
    treatment_percent  SMALLINT NOT NULL CHECK (treatment_percent BETWEEN 10 AND 90),
    baseline_bps       SMALLINT NOT NULL CHECK (baseline_bps BETWEEN 10 AND 9000),
    minimum_effect_bps SMALLINT NOT NULL CHECK (minimum_effect_bps BETWEEN 10 AND 5000),
    planned_control    INTEGER NOT NULL CHECK (planned_control > 0),
    planned_treatment  INTEGER NOT NULL CHECK (planned_treatment > 0),
    started_at         TIMESTAMPTZ NOT NULL,
    stopped_at         TIMESTAMPTZ CHECK (stopped_at >= started_at), -- NULL while running
    CHECK (baseline_bps + minimum_effect_bps <= 9900)
);

CREATE TABLE experiment_exposures (
    experiment_id BIGINT NOT NULL REFERENCES experiments (id) ON DELETE CASCADE,
    visitor_id    UUID NOT NULL,
    variant       TEXT NOT NULL CHECK (variant IN ('control', 'treatment')),
    exposed_at    TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (experiment_id, visitor_id) -- the first exposure counts (R4)
);
CREATE INDEX experiment_exposures_sample_idx
    ON experiment_exposures (experiment_id, variant, exposed_at, visitor_id);

-- No foreign key to bookings: seed -reset deletes those every night (R1).
CREATE TABLE visitor_bookings (
    event_id    UUID PRIMARY KEY,
    visitor_id  UUID NOT NULL,
    occurred_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX visitor_bookings_visitor_idx ON visitor_bookings (visitor_id, occurred_at);

ALTER TABLE processed_events DROP CONSTRAINT processed_events_consumer_check;
ALTER TABLE processed_events ADD CONSTRAINT processed_events_consumer_check
    CHECK (consumer IN ('email', 'analytics', 'experiments'));
-- Last: the running worker locks processed_events first, then bookings.
ALTER TABLE bookings ADD COLUMN visitor_id UUID; -- NULL without a valid header (R5)
```

Down: delete the `experiments` rows of `processed_events`, restore the old check, and drop the column and the three tables. Up, down, up ran on a seeded database. After `seed -reset`, one booking was gone and all 3 experiments, 109,001 exposures and 18,799 visitors' bookings were still there.

**No raw personal data:** a visitor ID is random. `bookings` links it to a user, so R18 treats it as private.

### 6.2 Assignment and exposure

```go
// Assign puts a visitor in "control" or "treatment". It reads no database.
func Assign(key string, treatmentPercent int, visitorID string) string {
	sum := sha256.Sum256([]byte(key + ":" + visitorID))
	if binary.BigEndian.Uint64(sum[:8])%100 < uint64(treatmentPercent) {
		return Treatment
	}
	return Control
}
```

A key can't contain `:`, so no two inputs give the same text. It is used once, forever: running an idea again needs a new key, which shuffles the visitors again. Numbers for the tests, from Python's `hashlib`:

| Visitor | `price-display` | `photo-size` |
| --- | --- | --- |
| `00000000-0000-4000-8000-000000000000` | 89 | 28 |
| `7f3c1e52-9a4b-4d6e-8c21-5b0f9e7a1d34` | 80 | 5 |

In the prototype, 1,000,000 visitors split 50.05% for `treatmentPercent` 50 and 10.04% for 10. Of the first group, 50.10% were in a second experiment's treatment.

**Assignment isn't exposure.** The web app asks for variants before it knows whether the visitor will reach the price. Counting everyone assigned would bury a real difference under visitors who saw nothing. So the web app reports the exposure itself. The API computes the variant again, which gives the same answer because a running experiment never changes (R7):

```sql
INSERT INTO experiment_exposures (experiment_id, visitor_id, variant, exposed_at)
SELECT id, $2, $3, $4 FROM experiments WHERE id = $1 AND stopped_at IS NULL
ON CONFLICT DO NOTHING
```

The handler reads the experiment first, for the `404`, the `409` and `treatment_percent`. The `stopped_at` in the `INSERT` covers a stop between the two.

An `INSERT` of 0 rows is either a repeat or such a stop. The handler then reads `stopped_at` again: `409` if it is set, else `204`. That is enough because a stop is permanent: if the experiment still runs now, it ran during the `INSERT`, so the visitor was already recorded.

**From booking to `visitor_bookings`.** `Book` writes `visitor_id` in its existing `INSERT`. The event doesn't change: 012's schema allows no new property, and an old worker would skip such an event and lose the guest's email. Instead the consumer looks the visitor up, as the email consumer does with the address:

```sql
INSERT INTO visitor_bookings (event_id, visitor_id, occurred_at)
SELECT $1, visitor_id, confirmed_at FROM bookings
WHERE id = $2 AND confirmed_at = $3 AND visitor_id IS NOT NULL
```

`confirmed_at` must equal the event's `occurredAt` (012 R3), because `seed -reset` restarts booking IDs. On a real booking made through the API, this stored 1 row, 0 rows for another time, and 0 without a visitor.

### 6.3 Endpoints

`api/openapi.yaml` 0.10.0. Every response has `Cache-Control: no-store`.

| Endpoint | Success |
| --- | --- |
| `GET /experiments/assignments` | `200 {"data":[{"experimentKey":"price-display","variant":"control"}]}` |
| `POST /experiments/{key}/exposures` | `204` |
| `POST /admin/experiments` | `201`, the experiment |
| `GET /admin/experiments` | `200`, a list |
| `POST /admin/experiments/{key}/stop` | `200`, the experiment |
| `GET /admin/experiments/{key}/results` | `200`, 6.4 |

`POST /bookings` gains an optional `X-Visitor-Id` header, and the `Error` enum gains `experiment_stopped`.

The body of a create, checked in this order after 008's rules for JSON bodies. A missing field, `null` or a value outside its range is a `400` naming the field:

| Field | Rule |
| --- | --- |
| `key` | `^[a-z][a-z0-9-]{2,49}$`, not starting with `sim-` |
| `description` | 1 to 200 characters after trimming, valid UTF-8, no control characters |
| `treatmentPercent` | whole number, 10 to 90 |
| `baselineBps` | whole number, 10 to 9000: the expected booking rate in hundredths of a percent, so 250 is 2.5% |
| `minimumEffectBps` | whole number, 10 to 5000: the smallest change worth finding, in the same unit. Its sum with `baselineBps` is at most 9900, else the error names this field |

An experiment in a response has these fields plus `plannedVisitors` (`control`, `treatment`), `simulated`, `startedAt`, and `stoppedAt`, which is `null` while it runs.

### 6.4 The result

**The plan (R8).** With `p1` the baseline, `p2 = p1 + effect`, `r` the treatment's share, `p̄ = (1−r)p1 + r·p2`, and `z` the normal quantiles 1.959964 and 0.841621:

```
N = ( 1.959964·√( p̄(1−p̄)·(1/(1−r) + 1/r) ) + 0.841621·√( p1(1−p1)/(1−r) + p2(1−p2)/r ) )² / effect²
control   = ⌈ max( (1−r)·N, 10 / min(p1, 1−p2) ) ⌉
treatment = ⌈ max(   r  ·N, 10 / min(p1, 1−p2) ) ⌉
```

| Baseline | Effect | Split | Control | Treatment |
| --- | --- | --- | --- | --- |
| 10% | 2 points | 50% | 3,841 | 3,841 |
| 2.5% | 0.5 points | 50% | 16,792 | 16,792 |
| 10% | 2 points | 10% | 18,691 | 2,077 |
| 0.1% | 50 points (the minimum decides) | 50% | 10,000 | 10,000 |
| 50% | 0.1 points (about the largest plan) | 10% | 19,622,178 | 2,180,242 |

For the first row, `scipy` gives a power of 80.002% with 3,841 visitors and 79.991% with 3,840. The plan is for a rise. An equal fall is found more often when the baseline is under 50% (87% for the first row) and less often above it (76% for 70% and 5 points).

**The counts (R11, R12).** The experiment and its counts are read in one `REPEATABLE READ` transaction, so a stop in between can't mix two answers. `as_of` is now, or the stop if that was earlier:

```sql
WITH e AS (
    SELECT id, planned_control, planned_treatment, LEAST($2::timestamptz, stopped_at) AS as_of
    FROM experiments WHERE id = $1
), ranked AS (
    SELECT x.variant, x.visitor_id, x.exposed_at,
           row_number() OVER (PARTITION BY x.variant ORDER BY x.exposed_at, x.visitor_id) AS n
    FROM e JOIN experiment_exposures x ON x.experiment_id = e.id AND x.exposed_at <= e.as_of
), sample AS (
    SELECT r.* FROM ranked r, e
    WHERE r.n <= CASE r.variant WHEN 'control' THEN e.planned_control ELSE e.planned_treatment END
), complete AS (
    SELECT CASE WHEN count(*) = (SELECT planned_control + planned_treatment FROM e)
                THEN max(exposed_at) END AS sample_full_at
    FROM sample
)
SELECT v.variant,
       (SELECT count(*) FROM ranked r WHERE r.variant = v.variant) AS visitors,
       (SELECT count(*) FROM ranked r, complete c
        WHERE r.variant = v.variant
          AND (c.sample_full_at IS NULL OR r.exposed_at <= c.sample_full_at)) AS split_visitors,
       (SELECT count(*) FROM sample s WHERE s.variant = v.variant) AS sample_visitors,
       (SELECT count(*) FROM sample s, e WHERE s.variant = v.variant AND EXISTS (
            SELECT FROM visitor_bookings b
            WHERE b.visitor_id = s.visitor_id AND b.occurred_at >= s.exposed_at
              AND b.occurred_at < s.exposed_at + interval '7 days'
              AND b.occurred_at <= e.as_of)) AS booked,
       (SELECT sample_full_at FROM complete) AS sample_full_at
FROM (VALUES ('control'), ('treatment')) AS v (variant)
ORDER BY v.variant
```

**P1.** Two experiments of 9,000 and 100,000 exposures over 20 days, with bookings before, during, exactly at the edges of, and after the 7 days, and some visitors with two. A separate Python program that reads the raw rows gave the same answer each time:

```
9,000 exposures, plan 3,841 + 3,841   visitors  split  sample  booked  full at
  asked while filling     control         2459   2459    2459     133
                          treatment       2431   2431    2431     161
  asked weeks later       control         4459   3841    3841     262  2026-12-07 03:27:19
                          treatment       4541   3847    3841     353  2026-12-07 03:27:19

100,000 exposures, full at 2026-11-26 17:56:13; booked, by when it was asked
  2026-12-01                 1106 / 1489
  2026-12-03 18:56:13        1168 / 1553   (7 days and 1 hour later: the verdict appears)
  2026-12-10, 2027-06-01     1168 / 1553
```

**The verdict,** in this order. `resultAt` is `sample_full_at` plus 7 days and 1 hour; the hour lets late events arrive.

1. No `sample_full_at`, or `as_of` is before `resultAt`: `collecting`, or `stopped_early` if stopped.
2. The split check fails (R14): `invalid_split`.
3. The z-test (R13). The p-value uses the pooled standard error, as `proportions_ztest` does by default. The interval uses the unpooled one, as `confint_proportions_2indep` does with `method='wald', compare='diff'`; its default method gives other digits.

**The p-value decides, and the interval can disagree near 0.05.** The test assumes that there is no difference, and the interval doesn't, so their standard errors differ. For 1,869 of 18,691 against 237 of 2,077, `p` is 0.0433 and the interval runs from −0.0002 to 0.0284. Over 2,000,000 simulated experiments each, with a 10% baseline and a 2-point effect, they disagreed in under 0.05% with an equal split and in up to 2.8% with 10% or 90%. One standard error for both would agree, but at those splits a pooled "95%" interval holds the true difference in 93% to 97% of experiments, and an unpooled test splits its 5% of false alarms into 2.1% and 3.0%.

For the smaller experiment above, asked weeks later, inside `data`:

```json
{
  "verdict": "treatment_better",
  "visitors": { "control": 4459, "treatment": 4541 },
  "booked": 615,
  "resultAt": "2026-12-14T04:27:19Z",
  "splitPValue": 0.9454435892,
  "test": {
    "control": { "visitors": 3841, "booked": 262, "rate": 0.0682114033 },
    "treatment": { "visitors": 3841, "booked": 353, "rate": 0.0919031502 },
    "difference": 0.0236917469,
    "low": 0.0115660251,
    "high": 0.0358174688,
    "pValue": 0.0001303426
  }
}
```

(`experiment` is left out here, and numbers are shortened to 10 decimals.) `booked` counts the sample, both variants together.

**P3.** `sample_full_at` is `NULL` until the sample is full and scans into a `*time.Time`. The counts are never `NULL`: the `VALUES` list gives `0` for a variant without rows.

| Field | `null` when |
| --- | --- |
| `resultAt` | The sample isn't full, or the verdict is `stopped_early` |
| `splitPValue` | There are no visitors |
| `test` | The verdict is `collecting`, `stopped_early` or `invalid_split` |
| `low`, `high` | Nobody booked, or everybody did. `pValue` is then `1` |

**Why these rules give honest answers.** The whole procedure, over 20,000 simulated experiments each:

| True rates | Better | Worse | `invalid_split` | If someone had looked 20 times |
| --- | --- | --- | --- | --- |
| 10% and 10% | 2.5% | 2.5% | 0.1% | 25.1% "significant" |
| 10% and 12% | 80.3% | 0% | 0.1% | |
| 90% and 90%, plan of 1,000 | 2.5% | 2.7% | 0.1% | 25.7% "significant" |

`splitPValue` is shown from the start, because a broken split is a bug to fix now. It is only a warning then: 0.8% of healthy experiments dip under 0.001 at one of 20 looks.

### 6.5 Simulation (R16, R17)

```
/simulate -key sim-price-display -baseline-bps 1000 -minimum-effect-bps 200 \
          -control-bps 1000 -treatment-bps 1200 -seed 1
```

These are the defaults, except `-key`, which is required. The first two make the plan, with an equal split. The next two are the true rates, 0 to 10000, which the test doesn't know. The visitor IDs come from a hash of the key, the seed and a counter, so two simulations never share a visitor.

- **Same code:** it calls `Assign` for each visitor until both variants are full, spreads the exposures over 20 days that ended 9 days ago, and prints what the results endpoint would return.
- **One transaction:** a failure leaves nothing. It includes an `ANALYZE` before the counts: in a table that Postgres still took for empty, a plan of 100,000 took 37 s to count, and 1.2 s with it.
- **No new pod:** the binary is in the API's image and runs inside the API's pod, like 008's `/promote`. It refuses a plan of over 100,000 visitors, so that it can't use up that pod's memory.
- **Stopped from the start,** so the site can never show a simulated experiment to anyone.
- **Labelled:** the description is written by the command: `Simulated visitors. True booking rates 10.00% and 12.00%, seed 1.`

**What we may claim.** The case study (019) can say that the method finds a known effect as often as planned (R15). It can't quote a simulated uplift as a result of Roomlock. About one simulation in five with these defaults misses the effect; that is what 80% power means, and the runbook says so.

### 6.6 Measurements (R19)

Local API and Postgres, default seed after `ANALYZE`, three running experiments, sequential HTTP requests, 5 uncounted first:

- **(a)** 100 `GET /experiments/assignments`, a new visitor each time.
- **(b)** 100 `POST /experiments/{key}/exposures`, a new visitor each time. Since 016 R6, each also needs its own `X-Real-Ip`.
- **(c)** 50 `GET /admin/experiments/{key}/results` for an experiment with plans of 16,792, 100,000 exposures and 18,000 visitors' bookings. In the prototype, the SQL alone took 185 ms at p50 and 194 ms at p95.

## 7. Alternatives and trade-offs

| Option | Pros | Cons | Decision |
| --- | --- | --- | --- |
| One answer at a planned size (chosen) vs a live p-value | Right as often as it says | No early win; the admin waits | Planned size (6.4) |
| The same vs a sequential test (always-valid p-values) | Sequential allows looking at any time | Harder to explain, and needs more visitors for the same power | Planned size. It is the method to try next |
| Randomize visitors (chosen) vs signed-in users | Search and hotel pages are public, so most visitors have no user | One person on two devices counts twice | Visitors |
| Hash (chosen) vs a stored assignment | No write and no lookup per visitor; can't disagree with itself | A running experiment can't change its split | Hash |
| A package in the API and worker (chosen) vs a separate service | No new pod: the memory limits already add up to the budget (014) | Shares the API's database and deploys | Package |
| Exposures straight to Postgres (chosen) vs through Redpanda | One write to one system, so nothing to keep in step | Every exposure is a database write | Postgres. Bookings already come through Redpanda |
| Visitor looked up by the consumer (chosen) vs added to the event | Old workers keep working during a deploy | The consumer reads the `bookings` table | Lookup (6.2) |
| Two fixed variants (chosen) vs a list of named ones | One comparison, one p-value | Three designs need two experiments | Two |

## 8. Test plan

| Requirement | How it is proven | Test name or measurement | Fails when |
| --- | --- | --- | --- |
| R1 | Up, down and up again, with rows from each consumer; the seed's `-reset` | `TestMigration_R1_ExperimentsUpAndDown`, `TestSeed_R1_ResetKeepsExperiments` | Down fails on a used table, or a foreign key lets the reseed delete results |
| R1 | The migration, up and down, against a worker stopped between its locks on `processed_events` and `bookings` | `TestMigration_R1_NoDeadlockWithTheWorker` | A deploy can deadlock with the worker and block every later one |
| R2 | 6.2's table; 1,000,000 visitors from a fixed seed | `TestAssign_R2_KnownBuckets`, `TestAssign_R2_SplitsEvenlyAndIndependently` | The hash changes, or leaves out the key |
| R3 | HTTP on its own database: none, two running, one stopped | `TestAssignments_R3_RunningExperimentsOnly` | A stopped one is listed, `null` replaces `[]`, or a row is written |
| R4 | HTTP: first, repeated, 50 at once, unknown, stopped, a repeat after the stop, and a stop between the read and the insert (`409`) | `TestExposure_R4_FirstOneCounts`, `TestExposure_R4_UnknownAndStopped` | A repeat moves the time or fails, or a stopped experiment grows or answers `204` |
| R5 | HTTP: valid, missing, two headers, uppercase, too long; a replay with another visitor; a booking the reconciler confirms | `TestBooking_R5_StoresTheVisitor` | A bad header refuses a booking, or the visitor is lost or replaced |
| R6 | A booking through Postgres, the relay, `kfake` and the consumer; each event twice; a cancellation; a booking ID used again after a reset | `TestExperiments_R6_BookingReachesTheVisitor`, `TestExperiments_R6_ReusedBookingID` | A booking is lost or counted twice, or goes to another visitor |
| R7 | HTTP table: each field missing, `null`, at and past each limit, in 6.3's order; a used key | `TestExperiments_R7_CreateChecksItsBody` | A bad plan is stored, or the error names another field |
| R8 | 6.4's table | `TestPlan_R8_KnownSizes` | The formula, the minimum or the rounding is wrong |
| R9 | HTTP: list two created in the same second, stop, stop again | `TestExperiments_R9_ListAndStop` | A second stop moves `stoppedAt`, or the order is wrong |
| R10 | HTTP: each admin endpoint without a session, and as a guest with a bad body | `TestExperiments_R10_AdminOnly` | A route is outside the admin group |
| R11 | Before the sample is full; full but too early; stopped in both cases; the whole body searched for a per-variant count | `TestResults_R11_NothingToPeekAt` | The body shows one variant's bookings, or a stopped experiment gets a verdict |
| R12 | Bookings one second before and exactly at each edge, two for one visitor; then later exposures, bookings and a stop, where only `visitors` may grow | `TestResults_R12_CountsTheWindow`, `TestResults_R12_NeverChanges` | An edge moves by a second, or the answer changes after it appeared |
| R13 | Values from `statsmodels`: a rise, a fall, no difference, 0 against 5, an unequal split where the interval includes 0 (6.4), nobody, everybody | `TestZTest_R13_KnownValues` | A standard error, tail or sign is wrong, or a value is `NaN` |
| R14 | Known chi-square values; a full sample with 10% of treatment lost | `TestSplit_R14_KnownValues`, `TestResults_R14_InvalidSplit` | A broken split gets a verdict, or visitors after the sample change the check |
| R15 | The Go functions, without a database, in seconds | `TestVerdict_R15_ErrorRates` | The plan and the test don't fit together |
| R16 | The same key and flags twice, the first in a transaction that is rolled back; counts from a separate Python program; another key; a taken key; a plan of 100,000; a failure halfway; Postgres's own statistics | `TestSimulate_R16_Repeatable`, `TestSimulate_R16_KnownCounts`, `TestSimulate_R16_FailureLeavesNothing`, `TestSimulate_R16_CountsWithFreshStatistics` | Counts differ between runs, half an experiment stays, or counting takes minutes |
| R16, R17 | Each bad flag, a key without `sim-`, and a plan just over 100,000 | `TestSimulate_R17_ChecksItsFlags` | A bad flag reaches the database, or `simulate` can use a real key |
| R17 | The API's refusal; `simulated` in every response; a simulated key asked for an exposure | `TestSimulated_R17_KeptApart` | A simulated experiment can look real |
| R18 | 014 R12's test, with a known visitor ID in every new call. The consumer's and `simulate`'s output, with a success and a failure each | `TestTelemetry_R12_NoPrivateValues`, `TestConsumer_R18_NoVisitorID`, `TestSimulate_R18_NoVisitorID` | The ID is in a log line, span, metric, event or response |
| R19 | Measured as in 6.6 | PR 4's body and section 11 | A p95 is over its limit |
| R20 | The rules' unit test, with a group that never committed | `014 R18: alert rules fire when they should` | The new group can stop without an alert |
| R20 | The whole worker, with the new consumer stuck | `TestWorker_R20_HealthzCoversExperiments` | The new consumer isn't in the health check |
| R20 | The existing admin check | `012 R21: memory limits and node usage fit the budget` | Limits pass 3,584 MiB |

**Isolation (P11).** Tests run in parallel on one Postgres.

- Each test makes its own experiment keys and visitor IDs, and reads only those. R3's list shows every running experiment, so that test gets its own database, like `TestAPI_R4_WritesReachTheCache`. So does the deadlock test of R1.
- Every test that uses these tables holds catalog lock `20091` shared. The migration and seed tests hold it exclusively. Relay tests then take `20093`, as in 012.
- Results take the time as an argument, so no test waits or changes a clock that others use.

## 9. Tasks

- [x] PR 1: migration `000008` and the statistics: `Assign`, the plan, both tests, the verdict (R1, R2, R8, R13 to R15). Tests of older down migrations run `000008`'s first.
- [x] PR 2: the endpoints except the results, OpenAPI first, and the visitor on `POST /bookings` (R3 to R5, R7, R9, R10, R17 and R18 for the API). 010's `POST /bookings` gets a pointer to R5.
- [x] PR 3: the consumer, the lag rule and the results endpoint (R6, R11, R12, R14, R18 for the consumer, R20). 012's R1 and R10 get a pointer to R6.
- [x] PR 4: `cmd/simulate`, the runbook section and the measurements (R16, R17, R18 for `simulate`, R19). After merging, Art runs one simulation with an effect and one without on staging.

## 10. Risks and open questions

- **A visitor can clear the cookie** and become a new one. This adds noise, not a false difference.
- **The z-test is an approximation.** At the plan's minimum of 10 expected bookings it still found a false difference in 5.6% of experiments, close enough to 5%.
- **A "wait and see" admin may stop early out of habit.** The API then gives no numbers, on purpose.
- **The worker gets a third Kafka client** in its 64 MiB. With two it used 7 MiB on staging (014 section 11). PR 3 measured both locally, idle: the third adds under 1 MiB.
- **Old exposures are never deleted.** They are small, and results need them. Spec 017 decides on retention with consent.
- **This is a risky spec,** so its code PRs get a security review: it adds admin endpoints and changes `POST /bookings`. The list in CONTRIBUTING.md has it from this PR on.

No [BLOCKING] questions.

**Before review** ([prevention rules](../../CONTRIBUTING.md#prevention-rules) P1, P3, P9, P10, P11):

- [x] P1: the counts were compared with a separate program, and the consumer's lookup and the reseed were run (6.1, 6.2, 6.4).
- [x] P3: the table in 6.4, `visitor_id` in R5, `stoppedAt` in 6.3.
- [x] P9: each fact is written once, and CI's limits hold. Sections 1 to 10 are about 5,100 words, over the 4,000 target: six endpoints, a consumer, a command and the statistics each need their rows.
- [x] P10: every row says when its test fails. The implementation PRs break the code once per new test.
- [x] P11: see "Isolation" in section 8.

## 11. Outcome

Shipped in four PRs, all merged on 2026-12-30: [#182](https://github.com/artaro/roomlock/pull/182) (tables, assignment and statistics), [#184](https://github.com/artaro/roomlock/pull/184) (endpoints, and the visitor on a booking), [#186](https://github.com/artaro/roomlock/pull/186) (the consumer and the results) and [#195](https://github.com/artaro/roomlock/pull/195) (`simulate` and the measurements). No requirement changed after approval, until spec 016 added a limit per address to R4.

**Does the method work?**

R15, the Go functions over 10,000 simulated experiments each (#182):

| True rates | Found a difference | Allowed |
| --- | --- | --- |
| 10% and 10% | 5.03% | 4% to 6% |
| 10% and 12% | 80.07%, all as `treatment_better` | 78% to 82% |

On staging, 2026-12-30, Art ran the runbook's two simulations. These visitors are invented, so the numbers say nothing about Roomlock's own. Both runs gave the same counts as a local run before them (R16):

| Key | True rates | Booked, of 3,841 each | p | Verdict |
| --- | --- | --- | --- | --- |
| `sim-price-display` | 10% and 12% | 369 and 461 | 0.0007 | `treatment_better` |
| `sim-no-difference` | 10% and 10% | 368 and 412 | 0.096 | `no_clear_difference` |

**Speed (R19),** as in 6.6, local, Postgres 16, before 016 limited exposures:

| Request | p50 | p95 | Limit for p95 |
| --- | --- | --- | --- |
| (a) Assignments | 0.20 ms | 0.33 ms | 10 ms |
| (b) An exposure | 0.37 ms | 0.57 ms | 10 ms |
| (c) Results, 100,000 exposures | 190 ms | 295 ms | 500 ms |

**Memory (R20):** no new pod and no higher limit. Locally and idle, the worker used 7.9 MiB with three consumers and 7.3 MiB with two. Its limit is 64 MiB. It wasn't measured again on staging.

**What surprised us**

- **Counting could take 37 seconds instead of one.** When Postgres's statistics say that a table is empty, it reads the whole bookings index once per visitor. That happened after many rows had been added and removed. It showed up only because two of about 50 test runs were strangely slow. `simulate` now runs `ANALYZE` first (6.5).
- **A migration could have deadlocked with the running worker.** Both lock the same two tables, in opposite order. Review 1 of #182 found it, and the migration now takes the worker's order.
- **The p-value and the interval can disagree.** Near 0.05, a result can be significant while its interval includes 0. We kept the two standard methods, let the p-value decide, and wrote down why (6.4).
- **An event couldn't carry the visitor.** An old worker would have skipped an event with a new field, and the guest's email with it. The consumer looks the visitor up instead (6.2).

**Reviews ([ADR 0008](../adr/0008-two-reviews-at-most.md))**

| | PRs | Reviews per PR | Blockers | Should-fix | Third reviews |
| --- | --- | --- | --- | --- | --- |
| 014's code PRs | 5 | 1, 1, 1, 1, 2 | 0 | 1 | none |
| 015's code PRs | 4 | 2, 2, 2, 1 | 0 | 3 | none |

The spec PR (#175) took two reviews.

**What we would do differently:** test the slow path on tables that have been used, not only on fresh ones. A new database hid both the 37 seconds and a test that passed for the wrong reason. Still open for later specs: real visitors come with 016, and consent and deleting their data with 017.

## 12. Interview notes

In [`docs/learn/015-experiment-service.md`](../learn/015-experiment-service.md).

## 13. Further reading

In [`docs/learn/015-experiment-service.md`](../learn/015-experiment-service.md).

## Changelog

- 2026-12-28: Draft created and opened for review.
- 2026-12-28: Review 1's 3 findings and 7 nits fixed ([PR #175](https://github.com/artaro/roomlock/pull/175)): how an exposure tells a repeat from a stop (6.2), a repeatable test for R16, when the interval and the p-value disagree (6.4), and exact wording in R8, R9, R12, R13, R16 and R18.
- 2026-12-28: Review 2 was clean. Status set to Approved; Art approves by merging.
- 2026-12-28: Implementing (PR 1, #182). No requirement changed.
- 2026-12-28: PR 1's review: migration `000008` changes `bookings` last (6.1), so it can't deadlock with the running worker. Section 8 gains its test.
- 2026-12-30: PR 2 (#184). No requirement changed. `openapi.yaml` 0.10.0 gets the results endpoint in PR 3, with its handler.
- 2026-12-30: PR 3 (#186). No requirement changed. Section 5 says when the new group can look late after its first deploy.
- 2026-12-30: PR 4 (#195). No requirement changed. `simulate` runs `ANALYZE` before it counts (6.5), and section 8 names three more of its tests.
- 2026-12-30: Done. Section 11 has the results. No requirement changed.
