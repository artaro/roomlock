# Runbook: staging

How to create, check and fix the staging environment of [spec 007](../specs/007-staging-deployment.md). Staging runs on one Oracle Cloud Always Free VM (Ampere A1, arm64) with k3s, at `https://staging.roomlock.dev` (domain bought at Cloudflare Registrar, DNS at Cloudflare). The host name lives in [`deploy/overlays/staging/staging.env`](../../deploy/overlays/staging/staging.env).

## 1. Create the server (once)

1. **Oracle Cloud account.** Sign up and pick the home region closest to Bangkok that has A1 capacity (Singapore first). Then upgrade the account to **Pay As You Go**: idle Always Free VMs on free-only accounts can be reclaimed. Usage inside the Always Free limits stays free. In Billing → Budgets, add a **budget of $1 with an alert at 100%**, so any charge shows up at once.
2. **Network.** Networking → Virtual cloud networks → *Start VCN wizard* → "Create VCN with Internet Connectivity". In the public subnet's **security list**, keep the SSH rule and add ingress rules for TCP **80**, **443** and **6443** from `0.0.0.0/0`. Nothing else.
3. **VM.** Compute → Instances → Create: image **Canonical Ubuntu 24.04** (aarch64), shape **VM.Standard.A1.Flex** with **2 OCPU and 12 GB** memory, the public subnet, a public IPv4, and your SSH public key. If it says "Out of host capacity", try another availability domain, or try again later. If it keeps failing, fall back to Hetzner CX23 (x86, about €6/month): the images are multi-arch, so nothing else changes.
4. **DNS.** In Cloudflare DNS for your domain, add an **A record** `staging` → the VM's public IP, **DNS only** (grey cloud: cert-manager must reach the server directly). Check it: `dig +short staging.<domain>` prints the IP.

## 2. Bootstrap k3s (once, and after changing `deploy/versions.env`, `deploy/cluster/` or `deploy/environment/`)

From a checkout of the repository:

```bash
deploy/bootstrap.sh staging ubuntu@<server ip> <your email>
```

It opens the server's own firewall (Oracle images reject everything but SSH) and installs k3s and cert-manager at the pinned versions. It then creates the namespace, the deployer credential and the Let's Encrypt issuers, keeps each environment to its own host name (spec 017 R1), and generates the Postgres password, which never leaves the server. Finally it proves a test certificate can be issued, and prints a kubeconfig between two marker lines. Running it again changes only what differs from the repository.

A deploy never applies `deploy/cluster/` or `deploy/environment/`, so after a merge that changes it, pull `main` and run the same command again. The printed kubeconfig is the same as before, so GitHub needs no change. For `traefik-config.yaml` (spec 021), k3s updates Traefik's service in the background within about a minute; new connections may fail for a few seconds meanwhile. For `deploy/environment/prometheus.yaml` (spec 014), Prometheus has no pod until this has run once; [section 9](#9-open-the-dashboards) says how to start it at once. Then run `deploy/verify.sh staging admin` as in [section 3](#3-check-it): `021 R3: Traefik keeps the client address` must pass.

Then, in GitHub:

1. **Settings → Environments → New environment `staging`.** Under *Deployment branches and tags*, choose **Selected branches** and add `main`. Add the secret **`STAGING_KUBECONFIG`** with the printed kubeconfig.
2. After the first merge that publishes images: **your profile → Packages**. For `roomlock-api`, `roomlock-web` and `roomlock-migrate`, open **Package settings → Change visibility → Public**. A package can only be made public after its first push.

## 3. Check it

- From anywhere: `deploy/verify.sh staging smoke <sha>` (public pages), and `deploy/verify.sh staging deployer` with `KUBECONFIG` set to the deploy kubeconfig (certificate, headers, ports, RBAC, and that the sign-in limit refuses an 11th attempt).
- On the server, from a fresh copy of the repository:

  ```bash
  d=$(mktemp -d) && git clone --depth 1 https://github.com/artaro/roomlock "$d" && sudo bash "$d/deploy/verify.sh" staging admin
  ```

  It takes a few minutes and checks Pod Security, the Secret, encryption at rest, the inventory window, a reseed keeping hotel ids, memory, that a search on the site is stored in Redis, and that Traefik keeps the client's address. For monitoring, it checks that every metric on the dashboards exists, that nobody can edit them or reach them from outside, and what Prometheus may read. It counts the memory of the whole server, so production is in that number too. Last, it restarts Prometheus and Tempo and looks for older data, so the dashboards have a gap of about a minute.

## 4. Fix things

**The certificate isn't issued.** Run `sudo k3s kubectl -n roomlock-staging describe certificate web-tls`, then the same for `challenges`. The usual causes:
- DNS doesn't point at the server yet.
- Cloudflare's proxy is on (orange cloud).
- Port 80 is closed in the security list or the server's iptables.

Let's Encrypt allows 5 certificates for the same host per week, so fix the cause before retrying.

**A migration failed and the schema is dirty.** The deploy stopped, and the old pods still serve. On the server:

```bash
sudo k3s kubectl -n roomlock-staging logs job/<migrate job name>
# The label lets the pod reach Postgres, and the sleep waits until that rule is in place.
# after fixing the migration in a PR, force the version back to the last good one:
sudo k3s kubectl -n roomlock-staging run migrate-fix --rm -it --restart=Never --labels db=true \
  --image=ghcr.io/artaro/roomlock-migrate:<live sha> --overrides='{"spec":{"securityContext":{"runAsNonRoot":true,"runAsUser":65532,"seccompProfile":{"type":"RuntimeDefault"}},"containers":[{"name":"m","image":"ghcr.io/artaro/roomlock-migrate:<live sha>","command":["sh","-c","sleep 5; migrate -path /migrations -database \"postgres://roomlock:<password>@postgres:5432/roomlock?sslmode=disable\" force <last good version>"],"securityContext":{"allowPrivilegeEscalation":false,"capabilities":{"drop":["ALL"]}}}]}}'
```

**A pod can't reach another one.** `deploy/base/network.yaml` lists who may connect to whom (spec 017 R3). A deploy adds those rules but never removes one, so after going back to a version from before them, its Jobs can't reach Postgres. Remove them by hand, and the next deploy of a newer version adds them again: `sudo k3s kubectl -n roomlock-staging delete networkpolicy --all`.

**Rotate the deploy credential** (or after a suspected leak). Run `sudo k3s kubectl -n roomlock-staging delete secret deployer-token`, re-run the bootstrap, and paste the new kubeconfig into the `staging` Environment. A pod can mount the Postgres Secret, so rotate the database password too: run `ALTER USER roomlock PASSWORD '<new hex>'` in `psql`, then replace both keys of Secret `postgres` and run `kubectl -n roomlock-staging rollout restart deploy/api deploy/worker`, which both read the password when they start.

**Staging has no data** (a new server or a lost volume). The next deploy seeds it (R24). To seed without deploying, run `sudo k3s kubectl -n roomlock-staging create job seed-now --from=cronjob/reseed`.

**Reseed staging now** (for example after a migration adds columns the seed fills, instead of waiting for the daily 03:00 Bangkok cron). Run `sudo k3s kubectl -n roomlock-staging create job reseed-now --from=cronjob/reseed`. Delete an earlier `reseed-now` job first if one already exists.

**Make someone an admin** (spec 008 R12). There is no admin password in git or in a Secret: the person signs up with their own password, then an operator promotes them. Until spec 011 adds a sign-up page, sign up through a port-forward on the server, because the API is not exposed outside the cluster:

```bash
sudo -v # ask for the sudo password now, not in the background
sudo k3s kubectl -n roomlock-staging port-forward deploy/api 18080:8080 &
PF_PID=$!; sleep 2 # give the port-forward a moment to listen
# Type the password at the prompt, so it stays out of the shell history.
read -rs -p 'Password: ' PW; echo
# printf is a shell builtin, so the password never shows up in a process's arguments (ps).
printf '{"email":"%s","password":"%s"}' 'you@example.com' "$PW" |
  curl -s -X POST http://127.0.0.1:18080/auth/signup -H 'Content-Type: application/json' --data-binary @-
unset PW
sudo kill "$PF_PID" # the port-forward runs as root
sudo k3s kubectl -n roomlock-staging exec deploy/api -- /promote -email you@example.com -role admin
```

A password containing `"` or `\` needs escaping for JSON. `/promote` runs inside the API pod, so it uses the pod's `DATABASE_URL` and no credential is typed. Running it again is harmless; `-role guest` demotes, and the change applies on the user's next request. It exits non-zero, changing nothing, on an unknown email, a role other than `guest` or `admin`, or extra arguments.

## 5. Fire drills

Actions → **Staging fire drill** → *Run workflow* on `main`, then pick a drill. Both are expected to end red while staging keeps serving the live commit (spec 007 section 6.6):

- `missing-image`: the web image points at a tag that doesn't exist. The rollout times out after 4 minutes, the deploy re-applies the live commit, and the summary says "rolled back" with the probe's counts.
- `failing-migration`: the migration Job asks for a version that doesn't exist. The deploy stops before any rollout.

## 6. Read the fake mailbox

Roomlock sends no real email (spec 012). The worker writes each confirmation and cancellation into the `sent_emails` table. On the server:

```sh
sudo k3s kubectl -n roomlock-staging exec postgres-0 -- psql -U roomlock -c \
  "SELECT id, to_address, subject, created_at FROM sent_emails ORDER BY id DESC LIMIT 10"
```

If a booking has no email after a minute, check the pipeline in order: `kubectl -n roomlock-staging get pods` (is `redpanda-0` ready?), `logs deploy/worker` (an `error` line names the topic, partition and offset of a bad message), and `SELECT count(*) FROM outbox_events WHERE published_at IS NULL` (rows that the API's relay hasn't published yet).

**`redpanda-0` or `postgres-0` stays broken after a deploy that fixes it.** Kubernetes doesn't replace a StatefulSet's pod that never became ready, even when the new version is correct. Delete the pod, and it starts again from the fixed version with its data: `sudo k3s kubectl -n roomlock-staging delete pod redpanda-0`.

## 7. Drill: broker down

This is spec 012 R22: bookings keep working while Redpanda is off, and the emails arrive once it is back. Run it on the server, with a signed-in test account on the site.

```sh
k="sudo k3s kubectl -n roomlock-staging"
$k scale statefulset/redpanda --replicas=0
# On the site: book a room, then cancel that booking. Both must succeed.
$k exec postgres-0 -- psql -U roomlock -c "SELECT event_type, published_at FROM outbox_events ORDER BY id DESC LIMIT 2"   # published_at is empty
$k scale statefulset/redpanda --replicas=1
$k wait --for=condition=Ready pod/redpanda-0 --timeout=300s; date -u                                                      # note this time
$k exec postgres-0 -- psql -U roomlock -c "SELECT kind, created_at FROM sent_emails ORDER BY id DESC LIMIT 2"             # both rows, once each
```

The drill passes when both `sent_emails` rows exist within 2 minutes of the pod becoming ready, with one row per kind. Record the time from ready to the second row in the spec's section 11.

## 8. Drill: Redis down

This is spec 013 R13: search and holds keep working while the search cache is off. Run it on the server, with a signed-in test account on the site.

```sh
k="sudo k3s kubectl -n roomlock-staging"
$k scale deploy/redis --replicas=0
$k wait --for=delete pod -l app=redis --timeout=60s
# On the site: search a city, open a hotel and reserve a room. The results and the checkout page must appear.
$k logs deploy/api --since=5m | grep 'search cache'    # one "search cache failing" line, not one per search
$k scale deploy/redis --replicas=1
$k rollout status deploy/redis --timeout=120s
```

Then run `deploy/verify.sh staging admin` as in [section 3](#3-check-it): `013 R13: search pages are cached in Redis` passes once the API uses Redis again, which takes at most 5 seconds. The drill passes when the search, the hold and that check all work. Record the result in the spec's section 11.

A deploy sets `replicas` back to 1, so don't merge during the drill. Redis restarting by itself is harmless: it comes back empty and fills again.

## 9. Open the dashboards

Grafana, Prometheus and Tempo (spec 014) have no address on the internet. This command, on your computer, opens a tunnel to Grafana until you press Ctrl+C:

```bash
ssh -t -L 3001:127.0.0.1:3001 ubuntu@<server ip> sudo k3s kubectl -n roomlock-staging port-forward service/grafana 3001:3000
```

Then open http://localhost:3001. There is no sign-in, and nobody can change anything: the dashboards are files in `deploy/base/monitoring/dashboards/`. Start with **Overview**, which lists the alerts that fire. Nobody is told about staging's; production's go to Discord ([its runbook](production.md#5-alerts)). To follow one request, copy the `request_id` from a line of the API's, the worker's or the web app's log into the box on **Requests**.

**Every panel says "No data".** Prometheus has no pod before the first bootstrap that knows its service account ([section 2](#2-bootstrap-k3s-once-and-after-changing-deployversionsenv-deploycluster-or-deployenvironment)). After that bootstrap, Kubernetes can wait up to 17 minutes before it tries again. To start it at once, run on the server:

```bash
sudo k3s kubectl -n roomlock-staging rollout restart statefulset/prometheus
```

## 10. Drill: monitoring down

This is spec 014 R22: the site works while Prometheus, Tempo and Grafana are all off. Run it on the server, with a signed-in test account on the site.

```sh
k="sudo k3s kubectl -n roomlock-staging"
$k scale deploy/grafana statefulset/prometheus statefulset/tempo --replicas=0
$k wait --for=delete pod/prometheus-0 pod/tempo-0 --timeout=90s
# On the site: search a city, open a hotel and reserve a room. The results and the checkout page must appear.
$k logs deploy/api --since=5m | grep 'traces not sent'    # at most one line a minute, not one per request
$k scale deploy/grafana statefulset/prometheus statefulset/tempo --replicas=1
$k rollout status statefulset/prometheus --timeout=120s
$k rollout status statefulset/tempo --timeout=120s
```

The drill passes when the search and the hold work. Record the result in the spec's section 11. The dashboards keep their data from before the drill and show a gap for it. A deploy sets `replicas` back to 1, so don't merge during the drill.

## 11. Simulate an experiment

This is spec 015 R16. It invents visitors who book at rates you choose, and prints what the results endpoint answers. It shows whether the method finds a known difference. **It says nothing about Roomlock's visitors, so never quote its numbers as a result of the site.** On the server, one with a real difference (10% and 12%, the defaults) and one without:

```sh
k="sudo k3s kubectl -n roomlock-staging exec deploy/api --"
$k /simulate -key sim-price-display
$k /simulate -key sim-no-difference -treatment-bps 1000
```

- **How to read it:** expect `treatment_better` for the first and `no_clear_difference` for the second, but not always. With these defaults, about one simulation in five misses the real difference, because the plan aims for 80% power. About one in twenty finds a difference that isn't there. About one in a thousand says `invalid_split`.
- **Other keys and seeds:** the same flags always give the same counts. Another key, or `-seed 2`, invents other visitors. Don't try seeds until one gives the answer you like.
- **It exits with status 1 and changes nothing** when the key was used before, doesn't start with `sim-`, a flag is out of range, or the plan is over 100,000 visitors. `/simulate -h` lists the flags.
- **It stays:** the experiment is listed as simulated and stopped, and no endpoint deletes it. The site never shows it to a visitor.

## 12. Run an experiment

This is spec 016. The price experiment asks whether an average price per night under the total makes more visitors book. You need an admin account ("Make someone an admin" in [section 4](#4-fix-things)). Everything happens on the site, under **Experiments** in the header.

**Start.**

1. Under "Start a price experiment", write a description. Keep the other values unless you have a reason: half of the visitors see the treatment, a usual booking rate of 10%, and a rise of 2 points.
2. Press **Check the plan**. It says how many visitors each variant needs, 3,841 with those values.
3. Press **Start experiment**. It can't be changed afterwards, only stopped, and a stop is for good.
4. Check it as a visitor: in a private window, open a hotel with dates at least 2 nights apart, press **Allow** in the banner and scroll to the first price. Reload the experiment's page: one variant has one more visitor. A browser counts once, and an address can add 20 visitors at once, then one every 5 minutes.

**Read.** The headline is the answer. Don't work out who is ahead before it has one.

| Headline | What to do |
| --- | --- |
| No result yet | Wait. With few visitors, this can take months. |
| Result on (a date) | Wait until then. The last visitors have 7 days to book. |
| The treatment did better, or worse | Decide, then stop it. "Borderline" means that it is a hint and not proof. |
| No clear difference | Keep today's price, then stop it. It doesn't show that both are equal. |
| No result: the split is broken | Stop it, find out why one variant loses visitors, and start again. |

"The split looks wrong" is an early warning of the last row. Look for the bug now: compare the two variants' visitors, and search the web logs for `recordExposure`.

**Stop.** Press **Stop**, then **Stop experiment**. Everyone sees today's price again on their next page. Before there is a verdict, a stop means that this experiment never gets one. To try again, start another: it gets the next key, such as `price-display-2`.

**If the site doesn't answer,** stop it in the database. This does the same as the button:

```sh
sudo k3s kubectl -n roomlock-staging exec postgres-0 -- psql -U roomlock -c \
  "UPDATE experiments SET stopped_at = now() WHERE key LIKE 'price-display%' AND stopped_at IS NULL"
```
