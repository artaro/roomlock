# Runbook: production

How to open, release, restore and repair `https://roomlock.dev` ([spec 017](../specs/017-production-release.md)). Production shares staging's server and lives in the namespace `roomlock-production`. The server itself, and problems that both environments can have, are in [staging's runbook](staging.md).

| Problem | Go to |
| --- | --- |
| A release made the site worse | [Section 2](#2-release-and-roll-back): roll back |
| Data was lost or damaged | [Section 4](#4-restore-a-backup) |
| Postgres doesn't start | [Postgres is down](#postgres-is-down) |
| A message on Discord | [Section 5](#5-alerts) |
| An email from GitHub: "Outside check" failed | [Section 6](#6-the-outside-check) |
| The server is gone | [A new server](#a-new-server) |

## 1. Go live (once)

Every step is Art's. Nothing is public before step 6.

1. **DNS.** In Cloudflare, add an **A record** `@` with the server's public IP, **DNS only** (grey cloud). `dig +short roomlock.dev` prints the IP.
2. **Backup storage.** In the Cloudflare dashboard, under **R2 object storage**:
   1. Create a private bucket, such as `roomlock-backups`.
   2. In its **Settings**, under **Bucket lock rules**, add a rule for the whole bucket: keep objects for **30 days**.
   3. Under **Object lifecycle rules**, add a rule for the whole bucket: delete objects after **31 days**.
   4. On R2's overview, next to **API Tokens**, select **Manage** and create a token: **Object Read & Write**, for this bucket only, without an end date. That permission can't change the lock. Keep the page with the access key ID, the secret access key and the endpoint open for step 5.
3. **The key that opens the backups.** On your own computer, install [`age`](https://github.com/FiloSottile/age#installation) and run `age-keygen`. Save the whole output in a password manager, and once more somewhere else. **Without the line `AGE-SECRET-KEY-...`, no backup can ever be opened.** Never put it on the server or on GitHub. The server gets only the public key, `age1...`, which is one very long line.
4. **Discord and GitHub.**
   1. In a private Discord channel: **Edit channel → Integrations → Webhooks → New webhook**, then copy its URL. Anyone with this URL can write to the channel.
   2. GitHub, **Settings → Environments → New environment `production`**: required reviewer **artaro**, no bypass for administrators, and only the branch `main`.
   3. GitHub, **Settings → Rules → Rulesets → New tag ruleset**, active, for the tags `v*`: restrict updates and deletions, with nobody on the bypass list.
   4. Make the package `roomlock-backup` **public**, as in [staging's section 2](staging.md#2-bootstrap-k3s-once-and-after-changing-deployversionsenv-deploycluster-or-deployenvironment). The server pulls it without a password.
5. **Bootstrap.** From an up-to-date checkout of `main`:

   ```bash
   deploy/bootstrap.sh production ubuntu@<server ip> <your email>
   ```

   It asks for the values of steps 2 to 4 and doesn't show the secret ones. An empty answer skips that Secret, and running it again asks only for what is missing. Save the kubeconfig that it prints as the secret **`PRODUCTION_KUBECONFIG`** in GitHub's environment `production`.
6. **Practise a release and a rollback** ([section 2](#2-release-and-roll-back)): release `v0.1.0`, then `v0.1.1`. Roll back to `v0.1.0`, and release `v0.1.1` again by hand. After `v0.1.0`, book a room on the site, because one check needs a booking's event. Then run section 3's checks, the one for the bucket too.
7. **Practise a restore** ([section 4](#4-restore-a-backup)): `--check` first, then a full one. Put the time that it prints into the spec's section 11.
8. **Practise an alert.** Send the test alert of [section 5](#5-alerts), and see two messages on Discord. On GitHub, run **Actions → Outside check → Run workflow** with the host `wrong.roomlock.dev`, and see GitHub's email.
9. **Open.** Create the repository variable **`PRODUCTION_LIVE`** with the value `true` (**Settings → Secrets and variables → Actions → Variables**), which starts the outside check. Then release `v1.0.0`.

## 2. Release and roll back

**Release** a commit of `main` that has passed on staging:

```bash
git fetch origin && git tag v1.4.0 <commit> && git push origin v1.4.0
```

The workflow **Release** checks the tag, tests the older version on the newer schema, and waits for Art's approval. Its summary says what happened. A release that fails after its migration goes back to the live version by itself.

**Roll back:** on GitHub, **Actions → Release → Run workflow** on `main`, with an older tag. It changes the code and never the data. It needs a Postgres that answers.

**A migration broke off.** Every release then stops before it changes anything. Repair the schema as in [staging's section 4](staging.md#4-fix-things), with the namespace `roomlock-production`.

## 3. Check it

On the server, from a fresh copy of the repository:

```bash
d=$(mktemp -d) && git clone https://github.com/artaro/roomlock "$d" && cd "$d"
git checkout "$(sudo k3s kubectl -n roomlock-production get deploy web -o jsonpath='{.metadata.annotations.roomlock/commit}')"
sudo bash deploy/verify.sh production admin
sudo bash deploy/verify.sh production bucket
```

`admin` takes a few minutes. Last, it restarts Prometheus and Tempo, so the dashboards have a gap of about a minute.

`bucket` stores one small file with the server's own credential, then tries to change and to delete it. The bucket must refuse both. It can't see for how long: look at both rules in Cloudflare.

**Make a backup now:** `sudo k3s kubectl -n roomlock-production create job backup-now --from=cronjob/backup`, then `logs -f job/backup-now`. Delete an earlier `backup-now` first.

**Dashboards:** [staging's section 9](staging.md#9-open-the-dashboards), with the namespace `roomlock-production`.

**Change a Secret.** For new R2 credentials, a new `age` key or a new webhook, delete the Secret and run the bootstrap again, which asks for it. Until then backups fail, and running pods keep the old webhook.

```bash
sudo k3s kubectl -n roomlock-production delete secret backup    # or: discord
```

After a new `age` key, keep the old one for 31 days: it opens the older backups.

## 4. Restore a backup

`restore.sh` runs on your computer. It needs SSH access to the server, `sudo` there without a password (Oracle's Ubuntu image has that), and the private key of section 1, step 3. **Don't release meanwhile.** Check out the live version first, because its smoke test decides whether the site works.

```bash
deploy/restore.sh --list ubuntu@<server ip>           # names are times in UTC, such as 2026-12-30T02-17-04Z
deploy/restore.sh --check ubuntu@<server ip> [name]   # tries the backup and the key, and changes nothing
deploy/restore.sh ubuntu@<server ip> [name]           # replaces the database
```

Without a name it takes the newest backup. It asks for the private key and doesn't show or store it.

**What is lost:** everything since the backup, so at most about an hour with the newest one. Everyone has to sign in again, visitors get new experiment IDs, and running experiments stop. Someone who stopped being an admin since the backup is one again, so look who is, on the server:

```bash
sudo k3s kubectl -n roomlock-production exec postgres-0 -c postgres -- psql -U postgres -d roomlock -c "SELECT email FROM users WHERE role = 'admin'"
```

**When it fails,** it says at which step. Before "Pause the jobs and stop the site", nothing has changed. After that, it starts the site again by itself. Running it again is safe.

**Undo a restore.** The replaced database is kept for 7 days as `roomlock_before_<time>`. On the server:

```bash
k="sudo k3s kubectl -n roomlock-production"
sql() { $k exec postgres-0 -c postgres -- psql -v ON_ERROR_STOP=1 -U postgres -d postgres -Atc "$1"; }
sql "SELECT datname FROM pg_database WHERE datname LIKE 'roomlock%'"
old=roomlock_before_<time>

for job in backup daily; do $k patch cronjob $job -p '{"spec":{"suspend":true}}'; done
$k scale deploy/web deploy/api deploy/worker --replicas=0
$k wait --for=delete pod -l 'app in (web, api, worker)' --timeout=90s
# Two statements in one -c are one transaction. The restored database gets a name that /daily doesn't drop.
sql "ALTER DATABASE roomlock RENAME TO roomlock_undone; ALTER DATABASE $old RENAME TO roomlock"
$k scale deploy/web deploy/api deploy/worker --replicas=1
for job in backup daily; do $k patch cronjob $job -p '{"spec":{"suspend":false}}'; done
# When the site works again: sql "DROP DATABASE roomlock_undone"
```

### Postgres is down

A rollback can't repair this. It first asks the database for its version, gets no answer, and stops without a change. Look for the reason first:

```bash
sudo k3s kubectl -n roomlock-production describe pod postgres-0 | tail -20
sudo k3s kubectl -n roomlock-production logs postgres-0 --previous --tail=50
```

**A release changed its manifest.** Put back the manifest of the last good version. It doesn't touch the data. On the server:

```bash
d=$(mktemp -d) && git clone https://github.com/artaro/roomlock "$d" && cd "$d"
git checkout v1.4.0    # the last good version
sudo k3s kubectl apply -k deploy/overlays/production -l app=postgres
sudo k3s kubectl -n roomlock-production rollout status statefulset/postgres --timeout=180s
```

If the pod is still the old one after a minute, delete it: `sudo k3s kubectl -n roomlock-production delete pod postgres-0`. Then roll back or release as usual.

**Its data is damaged.** Keep a copy of it, start with an empty volume, and restore:

```bash
k="sudo k3s kubectl -n roomlock-production"
$k scale statefulset/postgres --replicas=0
$k wait --for=delete pod/postgres-0 --timeout=90s
volume=$($k get pvc data-postgres-0 -o jsonpath='{.spec.volumeName}')
dir=$($k get pv "$volume" -o jsonpath='{.spec.local.path}{.spec.hostPath.path}')
sudo cp -a "$dir" /root/postgres-damaged && sudo ls /root/postgres-damaged    # must list "pgdata"
$k delete pvc data-postgres-0                                                 # deletes the original
$k scale statefulset/postgres --replicas=1
$k rollout status statefulset/postgres --timeout=180s
```

Then run `deploy/restore.sh` on your computer.

### A new server

The release workflow can't fill a new server: GitHub says that a version is live, but the database is empty. So start the last live version by hand, restore, and release again after that.

1. Create the server ([staging's section 1](staging.md#1-create-the-server-once)) and point both DNS records at it.
2. `deploy/bootstrap.sh both ubuntu@<new ip> <your email>`. For R2, the public key and Discord, give the old values. Replace both kubeconfigs on GitHub.
3. On the server, start the version that was live (`gh release list` shows the newest):

   ```bash
   d=$(mktemp -d) && git clone https://github.com/artaro/roomlock "$d" && cd "$d"
   git checkout v1.4.0
   sha=$(git rev-parse HEAD)
   sudo k3s kubectl kustomize deploy/overlays/production |
     sed -E "s#(image: ghcr.io/artaro/roomlock-[a-z]+)\$#\1:$sha#; s#^( +roomlock/commit:).*#\1 $sha#" |
     sudo k3s kubectl apply -f -
   sudo k3s kubectl -n roomlock-production rollout status statefulset/postgres --timeout=300s
   ```

   The API and the worker aren't ready yet, because the database is empty.
4. On your computer, with the same version checked out: `deploy/restore.sh ubuntu@<new ip>`.
5. Staging's data is made up: re-run the newest CI run of `main`, which deploys and seeds it.

## 5. Alerts

Alertmanager sends production's alerts to Discord, and one more message when each is over. It repeats one that stays after 12 hours. Once a day **Alerting works** arrives. **A day without that message means that alerting is broken:** run section 3's `admin` check.

Start with **Overview** on the dashboards. `k` below is `sudo k3s kubectl -n roomlock-production`.

| Alert | It means | Look at |
| --- | --- | --- |
| `ApiDown`, `WorkerDown` | No API or worker answers Prometheus | `k get pods`, then `k describe` and `k logs --previous` of that pod |
| `ApiErrorBudgetBurn` | Too many requests fail with a 5xx | The dashboard **Requests**. After a release: roll back |
| `SearchSlow` | Searches take too long | The pods' CPU, and Redis: `k logs deploy/api` |
| `OutboxStuck`, `ConsumerLagging` | Booking events wait. Bookings still work, the emails are late | `k logs deploy/worker`, `k get pod redpanda-0` |
| `TaskStale` | A background task of the worker stopped, such as releasing expired holds | `k logs deploy/worker`, then `k rollout restart deploy/worker` |
| `CertificateExpiring` | The renewal fails | [Staging's section 4](staging.md#4-fix-things), "The certificate isn't issued" |
| `DiskAlmostFull` | The server's disk, for both environments | `df -h`, `sudo du -xh --max-depth=2 /var/lib/rancher/k3s \| sort -h \| tail` |
| `MemoryNearLimit` | A container is close to being killed | The alert names it. After a release: roll back |
| `BackupStale` | No good backup for over 2 hours | `k get jobs`, then `k logs job/<newest backup>` names the step. After a leaked or expired credential: section 3, "Change a Secret" |
| `DailyStale` | `/daily` hasn't worked for over 26 hours. Soon the last nights can't be booked | `k logs job/<newest daily>`, then `k create job daily-now --from=cronjob/daily` |

Both of the last two also fire when the worker reports no times at all. Then `WorkerDown` or the worker's log has the reason.

**Send a test alert,** which ends after a minute. Both messages arrive within 2 minutes of their moment:

```bash
sudo k3s kubectl -n roomlock-production exec alertmanager-0 -- amtool alert add TestAlert \
  --alertmanager.url=http://localhost:9093 --end="$(date -u -d '+1 minute' +%Y-%m-%dT%H:%M:%SZ)"
```

## 6. The outside check

GitHub asks for the home page, a search, a hotel page and the certificate every 15 minutes, and emails Art when three tries fail. It is the only check that notices a dead server.

- **The site is down for you too:** try SSH. If the server answers, continue with `sudo k3s kubectl get pods -A`. If it doesn't, look at the VM in Oracle's console.
- **The site works for you:** open the failed run. The certificate counts as failed when it has less than 14 days left.
- **Planned work:** set `PRODUCTION_LIVE` to `false`, and back to `true` afterwards.
- **GitHub stops the schedule after 60 days without a commit,** and says so in an email. Enable it again under **Actions → Outside check**.
