# 007: Staging deployment

| | |
| --- | --- |
| Status | Done |
| Depends on | 006 (pages worth showing) |
| Implementation PRs | #35 (spec), #41, #42, #43, #44, #45, #46, #47, #48, #49, #50 |

## 1. Summary

Roomlock goes live. Every merge to `main` builds the API, web and migration images for both amd64 and arm64, pushes them to GitHub Container Registry, and deploys them to a single-node **k3s** cluster on one VPS, at a public **HTTPS** staging URL (`https://staging.<domain>`). The deploy runs migrations first, rolls out with no downtime, smoke-tests the live site, and rolls itself back when something fails. Before that, CI gets faster, so the loop from merge to live stays short.

**At a glance**

- **Key decision:** CI pushes each deploy to a single-node k3s cluster instead of running Argo CD, which costs about a gigabyte of memory. Migrations run as a Job before the rollout, and a failed rollout or smoke test rolls back by itself.
- **Result:** Pull request CI went from 6 min 15 s to 2 min 35 s (median). Deploys finished in under 10 minutes with 0 failed requests out of 160 probed, and the missing-image fire drill rolled back with 0 failures out of 180.
- **Read first:** 6.5 The deploy job.

## 2. Why

Today Roomlock only runs on a laptop or inside CI. A recruiter can read the code but can't click anything, and "it works on my machine" proves little about running software for real. Running it somewhere public raises questions the code never had to answer:

- **Which version is live?** Without a version stamp, "is my fix deployed?" is a guess.
- **What happens to users during a deploy?** Killing the old process and starting a new one drops every request in between.
- **What if the new version is broken?** Someone has to notice and undo it, ideally a machine, within minutes.
- **Where do secrets live?** The database password can't be in a public repository, and the CI credential shouldn't be able to do more than deploy.
- **Where does the schema change run?** Migrations must run once, before the new code needs them, and a failed migration must stop the deploy.

This spec answers each one with a requirement and a test, and it is the base that 014 (observability) and 017 (production) build on.

## 3. Concepts

**Containers and images.** An image is a frozen filesystem plus the command to run, built from a `Dockerfile`. A container is a running copy of it. Roomlock already builds two images in CI (`api`, `web`) and throws them away. Now they are pushed to a **registry** (GitHub Container Registry, `ghcr.io`) under a tag equal to the commit SHA, so "commit `4f06558`" and "the image running in staging" mean the same thing. A tag like `latest` is avoided because it moves: you can't tell what it pointed to yesterday. Read: [Docker: what is an image?](https://docs.docker.com/get-started/docker-concepts/the-basics/what-is-an-image/)

**Kubernetes in five objects.** Kubernetes runs containers from a description of the desired state and keeps reality matching it. A **Pod** is one or more containers running together. A **Deployment** says "keep N pods of this image running" and replaces them step by step when the image changes. A **Service** gives those pods one stable in-cluster address (`http://api:8080`). An **Ingress** routes outside HTTP traffic for a host name to a Service. A **Job** runs a pod to completion once (migrations); a **CronJob** runs one on a schedule (reseeding). **k3s** is a small, certified Kubernetes in one binary that fits a small server and bundles Traefik as the Ingress controller. Read: [Kubernetes basics tutorial](https://kubernetes.io/docs/tutorials/kubernetes-basics/), [k3s docs](https://docs.k3s.io/).

**Rolling updates and probes.** A **readiness probe** asks a pod "can you take traffic?" (`/readyz` for the API); until it says yes, the Service sends it nothing. With `maxUnavailable: 0` and `maxSurge: 1`, a Deployment starts the new pod first, waits until it is ready, and only then stops the old one. The old pod is taken out of the Service before it gets `SIGTERM`, and a short `preStop` pause gives the routers time to notice, so in-flight requests finish. That is how a deploy causes no errors. Read: [Kubernetes: performing a rolling update](https://kubernetes.io/docs/tutorials/kubernetes-basics/update/update-intro/).

**Ingress, TLS and ACME.** HTTPS needs a certificate signed by an authority browsers trust. **Let's Encrypt** issues them free through the ACME protocol: it gives a token, we serve it at `http://<host>/.well-known/acme-challenge/…`, which proves we control the domain, and it signs a certificate valid for 90 days. **cert-manager** runs in the cluster and does this for every Ingress that asks, and renews them well before they expire (Let's Encrypt certificates last 90 days today and get shorter from 2027, which is one more reason to automate renewal). Read: [cert-manager: securing Ingress resources](https://cert-manager.io/docs/usage/ingress/).

**Continuous deployment.** Continuous *integration* proves each change is good; continuous *deployment* ships every good change automatically. With trunk-based development there is no "staging branch": `main` is what staging runs, one merge behind at most. The deploy is a CI job, so its history, logs and who-triggered-it are in GitHub. Read: [Martin Fowler: continuous delivery](https://martinfowler.com/bliki/ContinuousDelivery.html).

**Migrations in a deploy (expand and contract).** The migration Job runs before the new pods start, while the old pods are still serving. So every migration must work with both the old and the new code: add a column first (expand), switch the code to it in the next deploy, drop the old column later (contract). This spec runs migrations safely; keeping each migration backward compatible is a review rule for the specs that write them. Read: [Prisma: expand and contract pattern](https://www.prisma.io/dataguide/types/relational/expand-and-contract-pattern).

**Secrets and least privilege.** A Kubernetes **Secret** holds the database password; it is created once on the server and never written to git. The CI job gets a **ServiceAccount** token that can deploy into one namespace and nothing else: it can't read Secrets through the API, can't touch other namespaces or cluster-wide objects, and, because the namespace enforces the **restricted Pod Security Standard**, can't start a privileged pod to escape onto the host. To be honest about the limit: anyone who can create a pod in a namespace can mount that namespace's Secrets into it, so a leaked token *can* get the staging database password. The damage stays inside one namespace of disposable data ("someone breaks staging"), not "someone owns the server". Read: [Kubernetes: Pod Security Standards](https://kubernetes.io/docs/concepts/security/pod-security-standards/).

**Multi-architecture images.** The staging server is an ARM machine (Oracle Cloud's free Ampere A1), while laptops and CI runners are mostly x86 (amd64). A binary built for one can't run on the other. An image can hold one variant per architecture under the same tag (a *manifest list*), and the server pulls the one that matches. Go cross-compiles easily; the web image's Node dependencies are built natively on each architecture, which GitHub's free ARM runners for public repositories make fast. Read: [Docker: multi-platform builds](https://docs.docker.com/build/building/multi-platform/).

**Path filters and required checks.** A docs-only PR doesn't need Playwright. CI can skip jobs whose files didn't change, but a skipped *workflow* leaves a required check "pending" forever and blocks the merge. So the workflow always runs, a first job works out what changed, heavy jobs skip themselves, and one final job (`CI ok`) passes when every job either passed or was skipped. Branch protection requires only that one. Read: [GitHub: handling skipped but required checks](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-protected-branches/troubleshooting-required-status-checks#handling-skipped-but-required-checks).

## 4. Scope

**In scope**

- Faster CI: a change-detection job, path-based skipping on PRs, Playwright sharding and caches, an aggregate `CI ok` check (R1–R3).
- Images for `api`, `web` and `migrate` pushed to `ghcr.io/artaro/roomlock-*` with the commit SHA as tag, on `main` only.
- `deploy/`: Kustomize manifests (cluster-level objects applied once by the bootstrap; Postgres StatefulSet, API and web Deployments and Services, Ingress, migration and seed Job templates, reseed CronJob applied by every deploy), a bootstrap script for a fresh server, a verification script, and a runbook (`docs/runbooks/staging.md`).
- A `-if-empty` flag for `cmd/seed`, so a fresh server gets data on its first deploy (R24).
- A `deploy-staging` job on `main` with a GitHub Environment named `staging`, rollback on failure, and a manual "fire drill" trigger.
- Web responses carry the commit SHA they were built from.
- `scripts/check_spec_tests.py` learns to find checks named in `deploy/*.sh`, so infra requirements are held to rule 6 like Go and web tests.

**Out of scope** (and where it goes)

- Production, release tags with approval, database backups, rate limiting, security headers beyond HSTS: 017.
- Metrics, dashboards, alerts (including "certificate renewal failed" and "disk almost full"): 014.
- Redis and Redpanda in the cluster: 012 and 013 add them to these manifests.
- Infrastructure as code for the server itself (Terraform or OpenTofu creating the VPS and firewall): the server is created once by hand following the runbook. Revisit in 017, where a second environment makes it pay off.
- A public API host. Only the web app is public; the browser never talks to the API (spec 006). A public API would need rate limiting first (017).
- Hotel photos (the unscheduled backlog item). Section 7 notes Cloudflare R2 as their likely home.

## 5. Requirements

Staging host below means `staging.<domain>`, set once in `deploy/overlays/staging`. "A deploy" means one run of the `deploy-staging` job.

**Faster CI**

| ID | Requirement |
| --- | --- |
| R1 | WHEN a pull request changes only files matching the `docs_only` filter (section 6.2), THE CI SHALL run only the `changes` job, the `checks` job (`check_spec_tests.py` with its self-test, `review_patterns.py`, `gitleaks`) and `CI ok`, report `CI ok` as passed, and the run SHALL take at most 90 seconds of wall time. |
| R2 | WHEN a pull request changes at least one file under `web/` (other paths may change too), THE CI run SHALL take at most 4 minutes of wall time, as the median of 5 such successful runs with warm caches (not the first run after a lockfile change). Baseline: 6 min 15 s, the median of the 4 successful PR runs after #32 (312, 317, 432 and 461 s). |
| R3 | WHEN a commit lands on `main`, THE CI SHALL run every job regardless of which files changed, and the deploy SHALL start only when all of them pass. |
| R4 | WHEN any job that CI ran fails or is cancelled, THE `CI ok` check SHALL fail; WHEN every job passed or was skipped by the change filter, it SHALL pass. |

"Wall time" in R1, R2 and R12 is a run's `updated_at` minus its `run_started_at` from the GitHub API, so queue time before the first job starts is not counted. `scripts/ci_timings.py` computes the baseline and the results the same way.

**Images and deploy**

| ID | Requirement |
| --- | --- |
| R5 | WHEN CI passes on a commit on `main`, THE pipeline SHALL push `ghcr.io/artaro/roomlock-api`, `roomlock-web` and `roomlock-migrate` tagged with the full 40-character commit SHA, each a manifest list with `linux/amd64` and `linux/arm64` images, and deploy exactly those tags to staging with no manual step. No other tag is ever deployed, except the fire drill's deliberately missing tag (section 6.6). |
| R6 | WHEN the staging host serves any page, THE response SHALL carry the header `X-Roomlock-Commit` with the full SHA of the commit the web image was built from. |
| R7 | WHEN a deploy starts, THE pipeline SHALL run a migration Job (`migrate up`, no retries) with the new migrate image and wait for it to finish before changing any Deployment. WHEN the Job fails or doesn't finish within 3 minutes, THE deploy SHALL stop with the old pods still serving, and the job SHALL fail. |
| R8 | WHEN a deploy rolls out new API and web images, a client requesting `/` and one search page on the staging host every 500 ms from before the rollout starts until the smoke test ends SHALL see 0 failed requests (a connection error, a timeout of 5 s, a status other than 200, or a search page with no `/hotels/<id>` link, since the page answers 200 with its error state when the API fails). Measured from the GitHub runner on 5 consecutive deploys. |
| R9 | WHEN a rollout doesn't become ready within 4 minutes, or the smoke test (R10) fails, THE deploy SHALL re-apply the manifests with the commit that was live before it started (read from the web Deployment's `roomlock/commit` annotation), wait until the staging host serves that `X-Roomlock-Commit` again, and fail. WHEN there was no previous commit (the first deploy), THE deploy SHALL fail without a rollback. Proven by the fire drill (section 6.6), which deploys an image tag that doesn't exist. |
| R10 | WHEN a rollout is ready, THE smoke test SHALL check, against the public staging host: `/` returns 200 with the new `X-Roomlock-Commit`; `/search?city=Bangkok&checkIn=<today+7>&checkOut=<today+9>&guests=2` returns 200 and links at least one `/hotels/<id>` page; the first such hotel page returns 200 and shows at least one room type. "Today" is the UTC date on the runner. |
| R11 | WHEN two commits land on `main` less than a minute apart, THE CI SHALL run for both, the deploys SHALL run one at a time, a running deploy SHALL never be cancelled, and the later commit SHALL be the one live at the end, even when the earlier commit's CI finishes last (its deploy sees that a newer commit is live and skips itself). |
| R12 | WHEN a commit lands on `main`, THE staging host SHALL serve it (R6) within 10 minutes of the merge, for each of 3 consecutive deploys. Measured from the commit's timestamp to the smoke test's pass, printed in the job summary. |

**Network, TLS and secrets**

| ID | Requirement |
| --- | --- |
| R13 | WHEN a client connects to `https://<staging host>`, THE server SHALL present a certificate from a publicly trusted authority (Let's Encrypt) that verifies with default settings (`curl` without `-k`), with at least 14 days left. WHEN a client uses `http://`, THE server SHALL answer a permanent redirect (301 or 308; Traefik's `redirectScheme` sends 301 for GET) to the same path on `https://`. HTTPS responses SHALL carry `Strict-Transport-Security: max-age=31536000` (no `includeSubDomains`, no `preload`, so a mistake can be undone). |
| R14 | WHEN anyone on the internet connects to the server, over IPv4 or IPv6, ONLY ports 22 (SSH, key only), 80, 443 and 6443 (the Kubernetes API, token only) SHALL accept connections. Postgres (5432) and the API (8080) SHALL not be reachable from outside the cluster, and `https://<staging host>/readyz` SHALL be served by the web app (its 404 page), not the API. |
| R15 | WHEN staging responses are served, THEY SHALL carry `X-Robots-Tag: noindex`, so a search engine never lists staging. |
| R16 | WHEN the CI's deploy credential is used, IT SHALL be allowed to create and update the namespace's Deployments, StatefulSets, Services, Ingresses, Traefik Middlewares, ConfigMaps, Jobs and CronJobs, and to read pods, pod logs and events, and SHALL be refused: reading or listing Secrets through the API, creating Roles or RoleBindings, any action in another namespace, any cluster-wide object, and `kubectl exec`. THE `staging` Environment, which holds the credential, SHALL accept deployments from `main` only. |
| R17 | WHEN any pod is created in the `roomlock-staging` namespace, THE cluster SHALL enforce the `restricted` Pod Security Standard, so a privileged, host-path or root pod is refused. |
| R18 | THE repository SHALL contain no secret: the Postgres password is generated on the server by the bootstrap script and lives only in a Kubernetes Secret (with k3s secrets encryption at rest on, as `k3s secrets-encrypt status` shows), and GitHub holds only the deploy credential, as a secret of the `staging` Environment. |

**Data and operations**

| ID | Requirement |
| --- | --- |
| R19 | WHEN the Postgres pod is deleted, or the server reboots, THE data SHALL survive: the hotel count before and after is the same, and the staging host serves search results again within 5 minutes of the server answering SSH. |
| R20 | AT any time, THE database SHALL hold inventory for every room type for every night from today to today + 89, where today is the current UTC date. The daily reseed (03:00 Asia/Bangkok, which is 20:00 UTC the day before) generates 91 days starting from its own UTC date to cover that. WHEN a reseed runs, every hotel SHALL keep the same `id`, name and city as before it (same seed, identities restarted). |
| R21 | (Numbers superseded by [spec 012 R21](012-events-and-outbox.md): 2,560 MiB of limits, 4,608 MiB in use.) WHEN staging is idle (no rollout, migration or reseed running), THE memory limits of all Roomlock pods SHALL add up to at most 1.5 GiB, and the node's memory in use (`kubectl top node`) SHALL be at most 3 GiB of 12 GiB, leaving most of the server for 012–014 (Redpanda, Redis, Prometheus, Grafana). |
| R22 | WHEN `deploy/bootstrap.sh` is run against a fresh Ubuntu 24.04 server, IT SHALL install pinned versions of k3s and cert-manager, apply `deploy/cluster/` (namespace, RBAC, certificate issuers), create the Postgres Secret, prove a test certificate can be issued from Let's Encrypt's staging authority, and print the deploy credential, so that one deploy afterwards brings staging up with data (R24). WHEN it is run a second time, IT SHALL leave k3s, cert-manager and every Kubernetes object unchanged and exit 0. |
| R23 | WHEN a requirement in this spec is proven by a check in `deploy/verify-staging.sh` (named `007 Rn: …`), THE spec checker SHALL find it as it finds Go and web tests, and fail the build for a Done spec whose named check doesn't exist. |
| R24 | WHEN a deploy finds the database has no hotels (a fresh server, or a lost volume), THE deploy SHALL seed it after migrating and before the rollout; WHEN hotels exist, THE seed step SHALL change nothing. |

### Edge cases and failure modes

- **CI on `main` fails:** no image is pushed and nothing deploys (R3, R5). Staging keeps the last good commit.
- **A migration fails halfway:** golang-migrate marks the schema dirty and the Job fails; the deploy stops before any new pod starts (R7). The old pods keep serving, because the failed migration's transaction rolled back (each migration file is one transaction). Fixing it is manual and in the runbook (`migrate force`).
- **The new image can't be pulled** (GHCR down, wrong tag): the new pod never becomes ready, the old one keeps serving (`maxUnavailable: 0`), the rollout times out and the previous commit is re-applied (R9). The fire drill is exactly this case.
- **The first deploy fails:** there is nothing to roll back to, so the job just fails (R9) and staging stays empty until a fixed commit deploys.
- **A deploy is re-run, or runs after a newer one:** the migration Job's name includes the run ID, so a re-run never collides with an old Job. A deploy whose commit is an ancestor of the live commit skips itself (R11).
- **The new pod starts but the site is broken** (bad config, pages erroring): the smoke test fails and the deploy rolls back (R9, R10).
- **Two merges in a row:** CI on `main` runs per commit, in parallel (R3, R11). Deploy jobs queue in one group; GitHub keeps one pending job per group, so with three quick merges the middle one's deploy may be cancelled while pending (its run shows the deploy as cancelled, and staging ends on the newest commit, which is what matters).
- **A PR's CI run is cancelled by a newer push:** fine, as today. A run on `main` is never cancelled, because cancelling mid-deploy could leave half the pods updated (R11).
- **Let's Encrypt rate limits** (5 certificates for the same host per week): the bootstrap first issues from Let's Encrypt's staging authority, and switches to the real one only once that works. The runbook says so.
- **DNS not yet pointing at the server:** the certificate stays pending and R13 fails; the runbook's first check is `dig +short staging.<domain>`.
- **Certificate renewal fails:** cert-manager retries; the verification script fails when fewer than 14 days are left (R13), so the next deploy shows it. Alerts come in 014.
- **Reseed timing:** the reseed runs at 20:00 UTC, before the UTC date changes, so it generates 91 days to keep today + 89 covered until the next run (R20).
- **Reseed during traffic:** the reseed `TRUNCATE`s and refills in one transaction, so a search during it waits for the lock instead of seeing half the data. If the wait passes the web's API timeout, that search shows the error state with "Try again". It runs at 03:00 Bangkok time to keep this rare; the measured duration goes in section 11.
- **The server is destroyed:** staging's data is disposable seed data, so recreating the server and rerunning the bootstrap plus one deploy restores it, data included (R22, R24). Backups come in 017, when there is data worth keeping.
- **The deploy credential leaks:** it can only act in one namespace and can't run privileged pods (R16, R17). It can still run a pod that mounts the Postgres Secret, so the staging database password should be treated as exposed too: the runbook's rotation step replaces both.
- **A workflow on another branch tries to use the credential:** the `staging` Environment only accepts `main` (R16).
- **Clock and "today":** the smoke test and the reseed both use UTC dates; a search 7 days out is always inside the 90 days of inventory (R10, R20).

**Before review** ([prevention rules](../../CONTRIBUTING.md#prevention-rules) P2, P4):

- [x] P2: the inputs here are file paths (R1: section 6.2 lists every filter's globs, and anything unlisted runs everything), commit SHAs (R5, R6: always the full 40 characters), the drill input (section 6.6: two allowed values, anything else fails the job before touching the cluster) and the smoke test's search, which uses fixed values (R10).
- [x] P4: every timing names what it measures and how many runs: wall time is defined under R4; R1 (one run), R2 (median of 5, warm caches), R8 (requests every 500 ms, 5 deploys), R12 (3 deploys, start and end points named), R19 (5 minutes from SSH answering), R21 (idle, defined).

### Assumptions

- Art creates one server and a DNS record for the staging host, following the runbook. Chosen by Art on 2026-12-08: **Oracle Cloud Always Free**, one Ampere A1 VM (arm64, 2 OCPU, 12 GB RAM, 50 GB boot volume, Ubuntu 24.04), with the account upgraded to Pay-As-You-Go so an idle free VM isn't reclaimed (it stays free inside the Always Free limits), and a `.com` domain from Cloudflare Registrar (about $10 a year) with DNS at Cloudflare. If no A1 capacity is available in the home region, the fallback is Hetzner CX23 (amd64, 4 GB, about €6 a month); the multi-arch images (R5) make that a change of server, not of pipeline.
- The repository stays public, so GHCR packages can be public and the cluster pulls images without a pull secret. Each package is switched to public once, by hand.
- Staging is the public demo until production exists (017), so "staging" is what recruiters see. Its data is reseeded daily and holds nothing worth backing up.
- GitHub-hosted runners reach the server over the internet; their IP ranges are too wide to firewall, so the Kubernetes API is protected by its token and TLS, not by an allow-list.

## 6. Design

### 6.1 Overview

```
 merge to main
      │
      ▼
 ┌──────────── GitHub Actions (ci.yml) ────────────┐
 │ changes ─► api, web (3 shards), stack ─► CI ok   │
 │                                   │             │
 │                         publish (main only)      │  ─── push ───►  ghcr.io/artaro/roomlock-{api,web,migrate}:<sha>
 │                                   │             │
 │                         deploy-staging           │  ─── kubectl (namespace token, :6443) ───┐
 └─────────────────────────────────────────────────┘                                         │
                                                                                              ▼
 ┌──────────────────────────── VPS: k3s (one node) ────────────────────────────────────────────┐
 │  Traefik (:80, :443) ─► Ingress staging.<domain> ─► web Service ─► web pod (Next)            │
 │        ▲  cert-manager (Let's Encrypt)                    │ API_URL=http://api:8080          │
 │                                                           ▼                                  │
 │                                                   api Service ─► api pod (Go)                │
 │                                                                     │                         │
 │   Jobs migrate-…, seed-…  ──────────────────────────►  postgres StatefulSet (PVC, local-path)  │
 │   CronJob reseed (03:00 Asia/Bangkok) ───────────────►                                       │
 └──────────────────────────────────────────────────────────────────────────────────────────────┘
```

### 6.2 CI changes (R1–R4)

- `ci.yml` keeps one workflow. A first job, `changes`, pipes `git diff --no-renames --name-only base...head` (a moved file counts at both its old and its new path) into `scripts/ci_changes.py` (with a self-test, `scripts/test_ci_changes.py`) and sets these outputs. On `push` to `main` and on `workflow_dispatch` every output is true (R3).

  | Output | True when a changed file matches |
  | --- | --- |
  | `api` | `api/**` |
  | `web` | `web/**`, `api/openapi.yaml` (the web job checks the types generated from it), `deploy/base/web.yaml` (a test on the real stack reads its health check paths) |
  | `deploy` | `deploy/**`, `**/Dockerfile`, `api/migrations.Dockerfile`, `web/package-lock.json`, `api/go.sum` |
  | `everything` | `.github/**`, `scripts/**`, `Makefile`, `docker-compose.yml`, `.editorconfig`, `.gitignore`: CI or shared tooling changed, so every job runs |
  | `docs_only` | every changed file matches `docs/**`, `.agents/**` (agent prompts and skills, which no build reads) or `*.md` at the repository root (`README.md`, `CONTRIBUTING.md`, …). A `.md` file under `api/` or `web/` counts as `api` or `web` |

  A file that matches none of the rows (a new top-level folder, say) sets `everything`, so the filter fails safe.
- Jobs: `checks` (spec and review scripts plus `gitleaks`; always runs), `api` (if `api` or `everything`), `web` (lint, format, tsc, Vitest, build, bundle budget), `web-e2e` (matrix of 3 Playwright shards with `--shard i/3`, each building the app itself in parallel with `web`, sharing the `.next/cache`), `stack` (if `api`, `web` or `everything`), `images` (on PRs, if `deploy` or `everything`, build only), and `ci-ok` (`if: always()`, needs all of them; fails when any result is `failure` or `cancelled`, R4).
- Caches: Playwright's browser folder keyed by the Playwright version, `web/.next/cache` keyed by the lockfile and source hash, Go modules and build cache through `setup-go` (already), Docker layers through the `gha` cache (already).
- `stack` and `images` no longer wait for the web job; the critical path becomes the slowest shard.
- Concurrency: pull requests keep `group: ci-<ref>` with `cancel-in-progress: true`. Runs on `main` get a group per commit (`ci-<sha>`), so they neither queue behind each other nor cancel each other, and every commit gets its own CI (R3, R11). The deploy job has its own group (6.5).
- `scripts/ci_timings.py` prints the wall time (defined under R4) of the last N successful runs, grouped by event and by which filters were true, from the GitHub API. R1, R2 and the README numbers come from it.
- **Art's step, just before merging PR 1:** in branch protection, replace the four required checks with `CI ok`. The old required checks are skipped on PRs that don't need them, and `Docker images build` no longer runs on every PR, so PR 1 can't merge until the switch is made, and nothing else is blocked in between.

### 6.3 Images (R5, R6)

- `publish` (main only, after `ci-ok`) builds each image natively in a matrix (`ubuntu-24.04` for amd64, `ubuntu-24.04-arm` for arm64, both free for public repositories), pushes them by digest, then joins them into one multi-arch tag with `docker buildx imagetools create`. No QEMU emulation, which would make the web build several times slower. It uses `docker/build-push-action`, tags `ghcr.io/artaro/roomlock-<name>:${{ github.sha }}`, labels `org.opencontainers.image.source` and `.revision`. It authenticates with the job's `GITHUB_TOKEN` (`packages: write`); no extra secret.
- `roomlock-migrate`: a new `api/migrations.Dockerfile`, `FROM migrate/migrate:v4.18.3`, copies `api/migrations`, runs as UID 65532.
- The web image takes a build argument `COMMIT_SHA`; `next.config.ts` adds `X-Roomlock-Commit` to every response through `headers()`. Built without it (local, PR), the header says `dev`. Unit test: `007 R6: commit header comes from COMMIT_SHA`.
- `publish` lands in PR 2, a PR before the deploy job, so the packages exist and Art can make them public before the first deploy tries to pull them. A package can't be made public before its first push.

### 6.4 Manifests (`deploy/`)

```
deploy/
  cluster/                 applied by bootstrap only, as the cluster admin:
                           namespace, deployer ServiceAccount, Role, RoleBinding, token Secret, ClusterIssuers
  base/                    applied by every deploy, as the deployer:
                           postgres, api, web, ingress, middlewares, reseed CronJob
  overlays/staging/        host name, issuer, resources, image tags; kustomization.yaml
  jobs/migrate.yaml        Job template (name and image filled in by the deploy job)
  jobs/seed-if-empty.yaml  Job template for R24
  bootstrap.sh             one-time server setup (R22)
  verify-staging.sh        checks named "007 Rn: …", in three modes (section 6.8)
  deploy.sh                the deploy steps of 6.5 and the fire drills of 6.6, run by CI
  probe.sh                 the request loop for R8
  install-kubectl.sh       kubectl at the server's Kubernetes version, checksum verified
  versions.env             pinned k3s and cert-manager versions
docs/runbooks/staging.md   create the server, firewall and DNS, bootstrap, publish and make packages public,
                           rotate the credential and the database password, fix a dirty migration
```

- **Namespace** `roomlock-staging` labelled `pod-security.kubernetes.io/enforce: restricted` (R17). Every pod sets `runAsNonRoot: true`, a numeric `runAsUser` (web 1000, api and migrate 65532, Postgres 70), `allowPrivilegeEscalation: false`, `capabilities.drop: [ALL]`, `seccompProfile: RuntimeDefault`.
- **Secret `postgres`** (created by bootstrap, never applied by a deploy) has two keys: `password` (`openssl rand -hex 32`, so no character needs escaping in a URL) and `database-url` (`postgres://roomlock:<password>@postgres:5432/roomlock?sslmode=disable`). Postgres reads `password` as `POSTGRES_PASSWORD`; the API, the migrate Job, the seed Job and the reseed CronJob read `database-url` as `DATABASE_URL` through `secretKeyRef`.
- **Postgres:** a StatefulSet with 1 replica, `postgres:17-alpine` (same as local and CI), a 10 Gi PVC from k3s's `local-path` class, `PGDATA` in a subfolder of the volume, a `pg_isready` readiness probe, a headless Service `postgres`. Memory limit 512 Mi.
- **API:** a Deployment with 1 replica, `maxSurge: 1`, `maxUnavailable: 0`, `progressDeadlineSeconds: 240`; readiness `/readyz`, liveness `/healthz` (both from 001); `preStop` sleep of 5 s (the native Kubernetes sleep action, since the image has no shell); `terminationGracePeriodSeconds: 20` (001's 10 s drain plus the pause). Memory limit 128 Mi.
- **Web:** the same rollout settings, `preStop` sleep of 5 s and `terminationGracePeriodSeconds: 20`; readiness and liveness `GET /` (the home page calls no API); `API_URL=http://api:8080`; memory limit 384 Mi. Node runs as PID 1 and exits on `SIGTERM` without draining, which is why the 5 s pause matters: the pod has left the Service's endpoints before the signal arrives, so no new request reaches it, and page requests take well under 5 s.
- Both Deployments carry the annotation `roomlock/commit: <sha>`, set by the overlay, which the deploy job reads to know what is live (R9, R11).
- **Ingress:** Traefik class, host `staging.<domain>`, `cert-manager.io/cluster-issuer: letsencrypt` (the issuer name is in the overlay), only `/` to the `web` Service. Traefik Middlewares: redirect HTTP to HTTPS (permanent), add `Strict-Transport-Security` and `X-Robots-Tag` (R13, R15).
- **Reseed CronJob:** `schedule: "0 3 * * *"`, `timeZone: Asia/Bangkok`, `concurrencyPolicy: Forbid`, runs `/seed -reset -days 91` from the API image of the same commit. The seed already truncates with `RESTART IDENTITY` and generates the same hotels from seed 42 (002 R13), so IDs stay stable (R20).
- **Seed if empty (R24):** a new `-if-empty` flag on `cmd/seed`: when `hotels` has any row it logs "already seeded" and exits 0 without writing; otherwise it seeds as usual (`-days 91`). Go test: `TestSeed_R24_IfEmptySkipsWhenHotelsExist`.
- **RBAC (R16):** ServiceAccount `deployer` with a Role in `roomlock-staging` allowing `get, list, watch, create, update, patch` on Deployments, StatefulSets, Services, Ingresses, ConfigMaps, Jobs, CronJobs and `middlewares.traefik.io`, `delete` on Jobs only (to clean old migration Jobs), and `get, list, watch` on Pods, `pods/log`, ReplicaSets and Events (for `rollout status` and printing a failed Job's logs). No `secrets`, no `pods/exec`, no `roles` or `rolebindings`, no ClusterRole. Its token is a long-lived `kubernetes.io/service-account-token` Secret, because GitHub Actions can't refresh short-lived tokens.

Memory limits at rest add up to 512 + 128 + 384 = 1,024 Mi, under R21's 1.5 GiB. The peak during a rollout is about 1,664 Mi (a surge API and web pod plus a migrate Job), for under a minute; R21 is measured at rest.

### 6.5 The deploy job (R7–R12, R24)

`deploy-staging` runs on `main` after `publish`, with `environment: { name: staging, url: https://staging.<domain> }` (so GitHub shows "deployed" on the repo page; the Environment allows `main` only) and `concurrency: { group: deploy-staging, cancel-in-progress: false }` (R11).

1. Write the kubeconfig from the `STAGING_KUBECONFIG` Environment secret. Read the live commit from the web Deployment's `roomlock/commit` annotation (empty on the first deploy).
2. If the live commit is set and this commit is an ancestor of it (`git merge-base --is-ancestor`), a newer commit is already live: write "superseded" in the summary and stop with success (R11).
3. Start `probe.sh` in the background (R8).
4. Create `migrate-<sha7>-<run id>` from `jobs/migrate.yaml` with the new migrate image, `backoffLimit: 0` and `activeDeadlineSeconds: 180`; wait for `complete` or `failed`. On failure: print the Job's logs, stop the probe, fail (R7).
5. Create `seed-<sha7>-<run id>` from `jobs/seed-if-empty.yaml` the same way; it does nothing when hotels exist (R24).
6. `kustomize edit set image` to the three SHA tags and set the `roomlock/commit` annotation, then `kubectl apply -k deploy/overlays/staging`.
7. `kubectl rollout status deployment/api deployment/web --timeout=240s`. On timeout: go to 9.
8. `verify-staging.sh smoke <sha>` (R10). On pass: stop the probe, print merge-to-live time and the probe's counts in the job summary, delete migrate and seed Jobs older than the last 5, done.
9. Rollback: if step 1 found no live commit, fail now. Otherwise set the images and annotation back to the live commit from step 1, `kubectl apply -k` again, `rollout status`, then poll the staging host until `X-Roomlock-Commit` equals that commit, up to 3 minutes. Fail the job either way (R9). This re-applies the whole overlay, so the CronJob's image goes back too, which `kubectl rollout undo` would not do.

After a successful deploy, `verify-staging.sh deployer` runs the checks the deploy credential can run (R5, R6, R13–R16) and fails the job, without a rollback, if any fails: those are properties of the environment, not of the commit.

### 6.6 Fire drills (R7, R9)

The deploy job also runs on `workflow_dispatch` from `main` with an input `drill`, which must be `missing-image` or `failing-migration` (any other value fails the job before it touches the cluster). Both reuse the live commit's images.

- `missing-image`: the web image points at the tag `drill-does-not-exist`. Expected: the new web pod can't pull, the rollout times out at 4 minutes, the rollback re-applies the live commit, the probe sees 0 failures because the old pod never stopped, and the job ends red with "rolled back" (R9).
- `failing-migration`: the migrate Job runs `migrate goto 99999999`, a version that doesn't exist, so it fails without touching the schema or marking it dirty. Expected: the deploy stops at step 4, no Deployment changes, the job ends red (R7).

The run links go into section 11.

### 6.7 Bootstrap (R18, R22)

`deploy/bootstrap.sh <ssh-target> <host> <acme-email>` runs from Art's computer (or through Claude on it, with Art's approval) and is safe to run again:

1. Over SSH: install k3s at `K3S_VERSION` from `versions.env` with `--secrets-encryption` and `--tls-san <server IP>`; skip it if that version already runs. (OS updates are left to `unattended-upgrades`, which the script turns on once; they are outside R22's "unchanged".) Check that SSH password login is off, and fail if it isn't.
2. Apply cert-manager at `CERT_MANAGER_VERSION` and wait for it.
3. `kubectl apply -k deploy/cluster` (namespace, deployer RBAC and token, ClusterIssuers `letsencrypt-staging` and `letsencrypt`), as the cluster admin.
4. Create Secret `postgres` (section 6.4) only if it doesn't exist yet, with `openssl rand -hex 32` on the server; the password never leaves the server.
5. Unless a valid certificate already exists for the host, issue a throwaway Certificate for the host from `letsencrypt-staging`, wait until it is Ready (this proves DNS, ports and the HTTP challenge work without using the real authority's rate limit), then delete it. The real certificate is issued by `letsencrypt` when the first deploy creates the Ingress.
6. Print a kubeconfig for `deployer` that points at `https://<server IP>:6443`, for Art to paste into the `staging` Environment's secret.

Two firewalls guard the server (R14). In the Oracle console, the VCN's security list allows inbound TCP 22, 80, 443 and 6443 and nothing else (runbook). On the server, Oracle's Ubuntu images ship `iptables` rules that reject everything but SSH; bootstrap step 1 inserts accept rules for 80, 443 and 6443 before the reject rule and saves them with `netfilter-persistent`, so they survive a reboot (R19). The VM has a public IPv4 only; IPv6 is not enabled on the VCN.

### 6.8 Verification script and spec checker (R23)

`verify-staging.sh` has three modes, each running only checks its credential can run:

| Mode | Runs as | Where | Checks |
| --- | --- | --- | --- |
| `smoke <sha>` | nobody (public HTTPS) | deploy job | R10 |
| `deployer` | the deploy credential | deploy job, after success | R5, R6, R13, R14 (from the runner: port scan and `/readyz`), R15, R16 (`kubectl auth can-i` table, plus the Environment's branch policy through the GitHub API) |
| `admin` | the k3s admin kubeconfig, over SSH | the runbook, and once in PR 4 | R17 (a privileged Pod with `--dry-run=server`, refused by Pod Security), R18 (Secret exists, `k3s secrets-encrypt status` says enabled), R20 (a `psql` query through `kubectl exec` on Postgres for the inventory window; the stable-IDs check snapshots the first and last hotel of each city, runs a reseed Job from the CronJob, and compares), R21 (`kubectl top node` and the summed limits) |

`check_spec_tests.py` also collects titles from `deploy/*.sh` written as `check "007 R13: certificate is trusted and has 14 days left"`, with the same matching rules as web test titles. `test_check_spec_tests.py` gets a case for a found and a missing shell check.

**Before review** ([prevention rules](../../CONTRIBUTING.md#prevention-rules) P1, P3):

- [x] P1: no requirement compares two endpoints; the reseed's stable IDs (R20) rest on 002 R13 and `TRUNCATE … RESTART IDENTITY`, and `verify-staging.sh admin` compares the first and last hotel of each city before and after a reseed. R20's window was checked against the seed code: `Today` is the UTC date (`time.Now().UTC()`), so a run at 20:00 UTC needs 91 days to cover today + 89 for the next 24 hours.
- [x] P1: no column is cast to text.
- [x] P3: missing values: the commit header is `dev` when `COMMIT_SHA` is unset (R6); no live commit annotation means a first deploy, which skips the ancestor check and the rollback (R9, R11); a missing Secret makes the Postgres pod fail to start, which the first deploy reports, and the bootstrap creates it before any deploy; a missing `STAGING_KUBECONFIG` fails the deploy job at step 1.

## 7. Alternatives and trade-offs

| Option | Pros | Cons | Decision |
| --- | --- | --- | --- |
| One VPS with k3s (chosen) vs a PaaS (Fly.io, Render, Railway) | Real Kubernetes, Ingress, TLS and RBAC to learn and show (Agoda runs Kubernetes); one fixed bill; room for Redpanda and Grafana later | We run the server: upgrades, disk, the firewall | k3s, as the backlog planned. The PaaS would hide exactly what this spec is for |
| Cloudflare Workers, Pages and D1 (Art asked, 2026-12-08) | Free tier, global CDN, no server | Workers run JS or WASM, not our Go binary (containers need the paid plan); D1 is SQLite, which has no `SELECT … FOR UPDATE` row locks that 009 depends on; no Kafka; 10 ms CPU per request on the free plan | Not as the platform. Cloudflare still fits around it: registrar and DNS for the domain, R2 for hotel photos (no egress fees), Turnstile for sign-up in 008, and its proxy in front of the server in 017 |
| Push-based deploy from Actions (chosen) vs GitOps pull (Argo CD, Flux) | Simple; deploy logs, smoke test and rollback in one job; nothing extra in the cluster | A credential to the cluster lives in GitHub, and port 6443 is open | Push, with the credential limited to one namespace (R16, R17). Argo CD needs about 0.5–1 GB of memory, which 012–014 will want. Flux's image automation commits tags back to git, which a protected `main` refuses. Worth revisiting for production (017) |
| Kustomize (chosen) vs Helm | Built into `kubectl`; plain YAML plus small patches; nothing to template | No packaging or release history | Kustomize. Helm pays off for software shipped to others; this is one app with one overlay (two in 017) |
| Postgres in the cluster (chosen) vs a managed database | No extra cost; same image as local and CI; learn StatefulSets and volumes | No automatic backups or failover; data on one disk | In the cluster, because staging data is disposable seed data. 017 adds backups and revisits a managed database for production |
| cert-manager (chosen) vs Traefik's built-in ACME | The standard way across Kubernetes; certificates are visible objects (`kubectl get certificate`); works with any Ingress controller | About 100 MB of memory and three more pods | cert-manager, since it transfers to any cluster |
| Migration Job before rollout (chosen) vs an init container in each API pod, vs the API migrating on start | Runs once per deploy; a failure stops the deploy cleanly; logs in one place | One more step in the pipeline | Job. Init containers would run once per pod and race when there are two |
| Path filters with an aggregate check (chosen) vs `paths:` on the workflow trigger | Required checks still report on every PR | One more job and a branch-protection change | Aggregate check. A skipped workflow leaves required checks pending forever |
| Roll back by re-applying the previous commit (chosen) vs `kubectl rollout undo` | Exact: images, annotation and CronJob all return to one known commit; works the same every time | Needs the live commit recorded (the annotation) | Re-apply. `rollout undo` returns each Deployment to its previous ReplicaSet, which after a drill or a partial deploy may not be the last good commit, and leaves the CronJob on the new image |
| Commit SHA tags (chosen) vs `latest` or semver tags | Each image maps to one commit; rollbacks are exact | Long tags | SHA tags. Semver tags come in 017 for production releases |

## 8. Test plan

| Requirement | How it is proven | Test name or measurement |
| --- | --- | --- |
| R1 | Measurement | A docs-only PR's run: jobs that ran and wall time, from `scripts/ci_timings.py`, in section 11 |
| R2 | Measurement | Median of 5 web PR runs from `scripts/ci_timings.py`, in section 11 and the README |
| R3 | CI step | The `changes` job sets every filter true on `push` to `main`; a docs-only commit on `main` shows all jobs ran (run link in section 11) |
| R4 | CI step + measurement | `ci-ok`'s check script; a PR where a shard fails shows `CI ok` red (run link in section 11) |
| R5 | Shell check | `007 R5: deployed images are the commit's SHA tags`, `007 R5: images have amd64 and arm64 variants` |
| R6 | Unit + shell check | `007 R6: commit header comes from COMMIT_SHA`, `007 R6: live commit header matches the deployed SHA` |
| R7 | Measurement | The `failing-migration` drill (section 6.6), run link in section 11 |
| R8 | Shell check + measurement | `probe.sh` counts in the job summary; 5 deploys listed in section 11. On a test cluster: `007 R8: a new middleware loses no request` |
| R9 | Measurement | The fire drill run (section 6.6), link in section 11 |
| R10 | Shell check | `007 R10: home, search and hotel pages work` |
| R11 | Measurement | Two merges within a minute; run links and the final live SHA in section 11 |
| R12 | Measurement | Merge-to-live times of 3 consecutive deploys from the job summaries, in section 11 |
| R13 | Shell check | `007 R13: certificate is trusted and has 14 days left`, `007 R13: http redirects permanently to https`, `007 R13: HSTS header is set` |
| R14 | Shell check | `007 R14: only ports 22, 80, 443 and 6443 are open`, `007 R14: the API is not public` |
| R15 | Shell check | `007 R15: noindex header is set` |
| R16 | Shell check | `007 R16: deployer can deploy and nothing more` (a table of `kubectl auth can-i` calls, one per allowed and refused action in R16), `007 R16: environment accepts main only` |
| R17 | Shell check (admin mode) | `007 R17: a privileged pod is refused` (`kubectl apply --dry-run=server` as the admin, so Pod Security, not RBAC, refuses it) |
| R18 | CI step + shell check (admin mode) | `gitleaks` scan in the `checks` job; `007 R18: postgres secret exists and is not in git`, `007 R18: secrets are encrypted at rest` |
| R19 | Measurement | Delete the Postgres pod, then reboot the server; hotel counts and recovery times in section 11 |
| R20 | Shell check (admin mode) | `007 R20: inventory covers today to today plus 89`, `007 R20: hotel ids survive a reseed` |
| R21 | Shell check (admin mode) | Superseded by spec 012 R21 (2,560 MiB of limits, 4,608 MiB in use): `012 R21: memory limits and node usage fit the budget` |
| R22 | Measurement | First bootstrap on the real server and a second run's "no changes" output, in section 11 |
| R23 | CI step + unit | `scripts/test_check_spec_tests.py` (finds a shell check, reports a missing one); this spec turning Done proves it finds the checks above |
| R24 | Integration + measurement | `TestSeed_R24_IfEmptySkipsWhenHotelsExist`, `TestSeed_R24_IfEmptySeedsAnEmptyDatabase`; the first deploy on the fresh server seeding it, in section 11 |

## 9. Tasks

- [x] PR 0 (chore, not a spec requirement): GitHub tracking. A milestone per spec (001–006 backfilled and closed, 007 open), one issue per PR from here on, and a project board whose built-in workflows move items to Done when an issue closes or a PR merges. The markdown files stay the source of truth.
- [x] PR 1: Faster CI: `changes`, split web jobs, shards, caches, `ci-ok`, `ci_timings.py`, before and after numbers in the README (R1–R4). Then Art switches the required check to `CI ok`.
- [x] PR 2: Images and manifests: migrate image, commit header, `publish` job, `seed -if-empty`, `deploy/` cluster, base and overlay, bootstrap, runbook, `verify-staging.sh`, spec checker change, `gitleaks` (R5's images, R6, R13–R18, R20–R24). After it merges, Art makes the three packages public, creates the server, firewall and DNS record, and the bootstrap is run once.
- [x] PR 3: The deploy: `deploy-staging` job, probe, rollback, fire drills (R5, R7–R12). First real deploy.
- [x] PR 4: Measurements and Done: both fire drills, `verify-staging.sh admin`, restart and reboot tests, timings; Outcome filled in; README gets the staging link and CI numbers (R7–R9, R11, R12, R19, R22, R24 measured).

## 10. Risks and open questions

- **Server and domain (decided by Art, 2026-12-08):** Oracle Cloud Always Free ARM plus a `.com` from Cloudflare Registrar (see Assumptions). Total about $10 a year. Not blocking: PR 1 and PR 2's code don't need the server.
- **Oracle free tier risks:** A1 capacity is often "out of host capacity" in busy regions, Oracle halved the free A1 allowance without notice in June 2026 (4 OCPU and 24 GB to 2 and 12), and free-only accounts can have idle VMs reclaimed. Mitigations: Pay-As-You-Go upgrade (reclaim rule doesn't apply), a budget alert at $1 in the Oracle console so any charge is noticed at once, and the Hetzner fallback, which needs only a new server and DNS record because images are multi-arch and the bootstrap is plain Ubuntu.
- **Postgres as UID 70 on `local-path`:** the `local-path` provisioner ignores `fsGroup`, so the data folder's permissions must let UID 70 write. It creates folders with mode 0777 today, and `PGDATA` in a subfolder lets `initdb` set its own mode. PR 2 verifies this on the real server; the fallback is an init container, which the restricted standard allows only without root, so the alternative is a namespace for data at the `baseline` level.
- **Latency:** the home region is chosen once at sign-up and can't change; Singapore is closest to Bangkok (about 30 ms) if it has A1 capacity, otherwise any region works for a demo.
- **GHCR package visibility:** new packages start private and can only be made public after their first push. `publish` lands in PR 2, a PR before the first deploy, so Art can switch the three packages to public in between (runbook).
- **Unscheduled backlog item:** "hotel photos and amenity badges" could come before or after this spec. This spec goes first because it's next in the backlog and a live URL helps every later spec; the photos item could follow as 007a before 008. Art decides when merging.

## 11. Outcome (filled in when Done)

Shipped in #41 (GitHub tracking), #42 (faster CI), #43 (images, manifests, bootstrap), #44 (publish on `main`), #45 (the deploy job and fire drills), #48 (the API waits for its database) and the measurement PRs #46, #47, #49 and this one. Staging runs at https://staging.roomlock.dev on one Oracle Cloud Always Free A1 VM (2 OCPU, 12 GB, Ubuntu 24.04, k3s v1.34.13), for the price of the domain. All 24 requirements have a test, a named check or a recorded measurement, and `check_spec_tests.py` finds every named check in section 8.

| Req | Result | Evidence |
| --- | --- | --- |
| R1 | A docs-only PR (#46) ran only `What changed`, `Spec and review checks` and `CI ok`, which passed; 18 s of wall time | [run 48400495139](https://github.com/artaro/roomlock/actions/runs/48400495139) |
| R2 | Median 155 s (2 min 35 s) over the 5 full-pipeline PR runs after #42 (141, 153, 155, 168, 189 s), down from the 6 min 15 s baseline | `scripts/ci_timings.py` |
| R3 | #46's commit on `main` changed only docs and still ran every job, then published and deployed | [run 48400957510](https://github.com/artaro/roomlock/actions/runs/48400957510) |
| R4 | A deliberately failing Playwright test in #47 failed shard 3 of 3; the other jobs passed, and `CI ok` failed. The test was removed in the next commit | [run 48407717126](https://github.com/artaro/roomlock/actions/runs/48407717126) |
| R7 | `failing-migration` drill: the migrate Job failed ("no migration found for version 99999999"), nothing rolled out, job red; probe 10 requests, 0 failures | [run 48395286577](https://github.com/artaro/roomlock/actions/runs/48395286577) |
| R9 | `missing-image` drill: `web` rollout passed its progress deadline, the deploy re-applied `de6d343` and saw it served again, job red with "rolled back"; probe 180 requests, 0 failures | [run 48396360680](https://github.com/artaro/roomlock/actions/runs/48396360680) |
| R8, R12 | Deploys on `main`, from the commit landing to a passing smoke test, with the probe's counts: #45 588 s (first deploy, nothing to probe); #46 367 s, 40/0; #47 341 s, 52/0; #48 388 s, 30/0; #49 459 s, 38/0. All under 10 minutes, 0 failed requests in 160. The fifth probed deploy is this PR's own merge; its result goes in the 007 milestone's description. The missing-image drill also probed a 4-minute broken rollout: 180/0 | runs [48392456673](https://github.com/artaro/roomlock/actions/runs/48392456673), [48400957510](https://github.com/artaro/roomlock/actions/runs/48400957510), [48409665321](https://github.com/artaro/roomlock/actions/runs/48409665321), [48412673930](https://github.com/artaro/roomlock/actions/runs/48412673930), [48412826188](https://github.com/artaro/roomlock/actions/runs/48412826188) |
| R11 | #48 and #49 merged 48 s apart. Both CI runs passed; the deploys ran one after the other (21:50:55–21:52:33 and 21:52:37–21:54:38 UTC), neither was cancelled, and staging ended on #49's commit `4c12b89` | runs 48412673930 and 48412826188 |
| R13–R16, R5, R6 | `verify-staging.sh deployer` after deploy 1: 11 of 11 checks passed | same run |
| R17, R18, R20, R21 | `verify-staging.sh admin` on the server (2026-12-09): 6 of 6 checks passed (privileged pod refused, Secret present and not in git, encryption at rest on, inventory covers today to today + 89, hotel ids survive a reseed, memory within budget) | Art's run |
| R19 | Deleting the Postgres pod: 500 hotels before and after. Rebooting the server: 500 hotels after, Postgres answered about 23 s after SSH did, and the search page served hotels again within 1–2 minutes | Art's run, 2026-12-09 |
| R22 | First bootstrap on a fresh Ubuntu 24.04 A1 VM: every step passed, including the Let's Encrypt staging test certificate. Second run: firewall and both installs "already", every object `unchanged`, Secret and certificate kept, exit 0 | Art's runs |
| R24 | Deploy 1 found an empty database and seeded it before the rollout | run 48392456673 |

**What changed from the spec while building:**
- Postgres is applied before the migration Job, which needs a database on the first deploy (PR 3).
- The smoke test retries for up to 3 minutes. It failed once on most deploys right after the rollout and then passed: on the first deploy the certificate wasn't issued yet, and later Traefik still routed a request to the old pod for a moment. The probe counts no failures in those moments, so users didn't see one; the check is just stricter than a user (it wants the new commit's header).
- The fire drills are their own workflow with a choice input, so a drill doesn't rerun CI.
- The reboot test (R19) passed, but showed that the API could start before Postgres and exit, leaving recovery to Kubernetes' restart back-off of up to 5 minutes. #48 makes it wait 20 s for the database.
- The first VM came up with Ubuntu 20.04, the console's default, and was replaced before the bootstrap.

**Lessons:**
- **Fire drills are cheap and convincing.** Two manual runs proved the rollback and the stop-before-rollout paths on the real cluster, with the probe showing users saw nothing; reading the code would not have.
- **GitHub Actions' `success()` skips a job whenever any ancestor was skipped**, even through a job that passed. Every job after an aggregate check needs `always()` plus its direct dependency's result (#44).
- **A Ruleset is not branch protection.** The `staging` Environment's "protected branches only" option let every branch deploy, because rulesets don't count; it has to name `main` explicitly.
- **Free tiers need care, not money:** a Pay-As-You-Go upgrade so the VM isn't reclaimed, a $1 budget alert, and a check of the OS image before the bootstrap.

## 12. Interview notes

"Roomlock deploys every merge to a k3s cluster on one VPS. CI builds images tagged with the commit SHA, so every response says which commit served it. The deploy runs migrations as a Job first, so a bad migration stops everything before any new pod starts. Rollouts start the new pod, wait for its readiness probe, and only then drain the old one, and I prove 'zero downtime' with a probe hitting the site every 500 ms during each deploy. If the rollout or the smoke test fails, the pipeline rolls back by itself; I run a fire drill with an image that doesn't exist to prove it. The CI credential can only deploy into one namespace, and the namespace refuses privileged pods, so a leaked token can't take over the server. The trade-off I'd defend: push-based deploys instead of Argo CD, because Argo CD costs about a gigabyte of memory for something one CI job can do, and the push job keeps deploy, smoke test and rollback in one log."

## 13. Further reading

- [k3s: quick start and architecture](https://docs.k3s.io/quick-start)
- [Kubernetes: Deployments, rolling updates and rollbacks](https://kubernetes.io/docs/concepts/workloads/controllers/deployment/)
- [Kubernetes: configure liveness, readiness and startup probes](https://kubernetes.io/docs/tasks/configure-pod-container/configure-liveness-readiness-startup-probes/)
- [Kubernetes: RBAC authorization](https://kubernetes.io/docs/reference/access-authn-authz/rbac/)
- [Let's Encrypt: how it works](https://letsencrypt.org/how-it-works/)
- [GitHub: using environments for deployment](https://docs.github.com/en/actions/managing-workflow-runs-and-deployments/managing-deployments/managing-environments-for-deployment)

## Changelog

- 2026-12-08: Draft created. CI baseline measured from the GitHub API before writing R1 and R2.
- 2026-12-08: Independent full review (5 blockers, 15 should-fix, 6 nits), all fixed before handover. Namespace, RBAC and issuers moved to `deploy/cluster/`, applied by the bootstrap, since the deployer can't create cluster objects or Roles. New R24 seeds an empty database on deploy, because nothing else would before the first 03:00 reseed. The reseed generates 91 days, because it runs at 20:00 UTC. Rollback re-applies the previous commit instead of `rollout undo`, and a first deploy fails without one. CI on `main` runs per commit, and a deploy older than the live commit skips itself. Checks that need admin rights moved to an admin mode. The Environment accepts `main` only. Plus filter globs, the Secret layout, migrate Job limits, a migration fire drill, wall time defined, and smaller fixes.
- 2026-12-08: Art chose Oracle Cloud Always Free (Ampere A1, arm64) and a `.com` from Cloudflare Registrar. Images become multi-arch (R5), built natively on amd64 and arm64 runners; R21's node budget is now 3 of 12 GiB; the firewall section covers Oracle's security list and the image's `iptables` rules; Hetzner CX23 stays as the fallback.
- 2026-12-08: PR 1 detects changes with a small tested script (`scripts/ci_changes.py`) instead of `dorny/paths-filter`: no third-party action to pin, and the same rules classify past runs in `ci_timings.py`. Each e2e shard builds the app itself rather than downloading one build, so the shards start at once; `.next/cache` is shared through the Actions cache.
- 2026-12-08: PR 2 (#43). The bootstrap is two scripts: `bootstrap.sh` runs locally and copies `deploy/` to the server, and `bootstrap-server.sh` runs there as root. The server script also removes the Oracle image's `FORWARD … REJECT` rule and accepts pod (10.42.0.0/16) and service (10.43.0.0/16) traffic, without which k3s networking breaks. The host name sits in `deploy/overlays/staging/staging.env` and reaches the Ingress through a kustomize replacement. `gitleaks` ignores one false positive (a base64 cursor in a test) in `.gitleaksignore`.
- 2026-12-09: #44 fixed `publish` being skipped on `main`: `CI ok` depends on PR-only jobs, and a skipped ancestor makes the default `success()` false, so `publish`, `manifests` and the deploy job use `always()` plus their direct dependency's result.
- 2026-12-09: PR 3. The steps of 6.5 live in `deploy/deploy.sh`, so CI and the drills run the same code. The deploy applies the Postgres StatefulSet and Service first (selected by label `app=postgres`), since the migration of step 4 needs a database on the first deploy; Postgres isn't a Deployment, so R7 still holds. The image tags and commit annotation go into a generated overlay on top of `overlays/staging` instead of `kustomize edit`, so the runner needs only kubectl. The smoke test is retried for up to 3 minutes, because on a first deploy the certificate is issued only after the Ingress exists. The probe runs only when a commit is live. The drills are a separate workflow (`staging-drill.yml`) with a choice input, in the same `deploy-staging` concurrency group, so a drill doesn't rerun CI; `deploy.sh` still rejects any other drill name.
- 2026-12-09: The first VM came up with Ubuntu 20.04 (the console's default image) and was replaced with 24.04 before the bootstrap, since 20.04's standard support has ended. First deploy, both fire drills and the first admin checks recorded in section 11.
- 2026-12-09: The reboot test showed the API can start before Postgres. It used to exit at once and rely on Kubernetes' restart back-off, which grows to 5 minutes and could break R19, so #48 makes it wait up to 20 s for the database (under the liveness probe's 30 s); startup still fails on a database that never answers (001 R3). #48 and #49 were merged less than a minute apart for R11.
- 2026-12-09: Done. Deploys 3–5 (#47, #48, #49) measured; #48 and #49 merged 48 s apart for R11; second bootstrap run unchanged (R22). Outcome filled in.
- 2026-12-11: `.agents/**` (Antigravity's prompts, subagents and skills) joins the `docs_only` filter in 6.2, so a prompt-only change no longer runs every job; it builds nothing, and `CI ok` still runs the checks job. Covered by `scripts/test_ci_changes.py`.
- 2026-12-11: The deploy pulls the web image onto the node with a `prepull` Job (up to 10 minutes) before migrating. GHCR took 4 m 1 s to deliver the 92 MB web image on 2026-12-11, which used up the rollout's 4-minute limit and rolled back #54, #56, #57 and #62. The rollout limit (R9) now measures only startup. The missing-image drill still pre-pulls the real image, so it still fails in the rollout.
- 2026-12-19: Added "At a glance" to section 1 (key decision, result, where to start reading). No requirement or design changed.
- 2026-12-19: Spec 012 PR 4 raises R21's numbers to 2,560 MiB of limits and 4,608 MiB of node memory in use, for Redpanda and the worker. The shell check is now named `012 R21: memory limits and node usage fit the budget`; section 11's 2026-12-09 run measured the old numbers.
- 2026-12-28: The change filter runs the web jobs for `api/openapi.yaml` and `deploy/base/web.yaml`, and counts a moved file at both paths (6.2). Each gap let a pull request skip a job that its change could break. The self-test now looks for such files (rule P15).
- 2026-12-30: Spec 017 PR 1 makes the scripts take the environment's name: `verify-staging.sh` is now `verify.sh staging`, and `bootstrap.sh staging <ssh-target> <acme-email>` reads the host from the overlay. The namespace and the deployer moved from `deploy/cluster/` to `deploy/environment/`, and the deployer may also apply NetworkPolicies (R16). Two checks lost the word "staging" from their names. No requirement changed.
- 2026-12-30: A deploy applies Traefik's middlewares before the Ingresses (6.5, step 6). Before, a deploy that added a middleware answered 404 for about a second: #193's lost 2 of 45 requests (R8). No requirement changed.
- 2026-12-30: Spec 017 PR 2: a deploy takes the manifests, the Jobs and the smoke test from the commit that it deploys, and a rollback those of the live commit (6.5, step 9). Before, a rollback applied the new manifests with the old images. A manifest that can't be applied, or a Postgres that isn't ready, now rolls back too (R9). No requirement changed.
