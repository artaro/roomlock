# 017: Production release, learning notes

The contract is [spec 017](../specs/017-production-release.md). This file explains the ideas behind it. Limits per address are in [021's notes](021-sign-in-limits-and-security-headers.md), and metrics and alerts in [014's](014-observability.md).

## Concepts

**Promote, don't rebuild.** Staging tested one exact image. If production built its own from the same code, a dependency could have changed in between, and nobody would have tested the result. So the release only moves the same image to another place. The version tag is a name for a commit that already ran, not a new build. [The Twelve-Factor App: Build, release, run](https://12factor.net/build-release-run).

**A deploy isn't a release.** On staging, a merge goes live by itself. In production, a person decides that the public gets it. The checks run before the question, because a person who is asked to approve something unchecked will press the button and learn nothing. [GitHub: Deployments and environments](https://docs.github.com/en/actions/reference/workflows-and-actions/deployments-and-environments).

**Why a rollback can fail on the database.** Going back to yesterday's code takes seconds. Going back to yesterday's schema would delete what guests wrote today. So the schema only moves forward, and the older code has to live with it. The usual way is expand and contract: first add the new column and write both, later remove the old one, in two releases. That is easy to promise and easy to break, so we ask the older version's own tests. They describe everything that code expects from its database, and we already have them. [Martin Fowler: Parallel Change](https://martinfowler.com/bliki/ParallelChange.html).

**A backup is a restore.** A file in a bucket proves only that something was uploaded. In the prototype, we cut a dump in half. The tool that lists its contents was happy, because the list is at the start of the file. Only the restore noticed. So each backup is restored once before it's stored, and a person practises the whole thing before they need it. [PostgreSQL: SQL Dump](https://www.postgresql.org/docs/17/backup-dump.html).

**How much can we lose, and for how long?** Two numbers describe every backup plan. The recovery point is how much of the newest data is gone: with a backup every hour, up to an hour. The recovery time is how long the site is down. Both can be made smaller with money and moving parts. Choose them from what the data is worth, and then measure them.

**Who can destroy the backups?** Ransomware deletes them first. A server that can upload needs a credential, and whoever takes the server has it too. Two locks help. The files are encrypted with a public key, so the server can write what it can't read. And the storage refuses to delete anything for 30 days, whoever asks. [Cloudflare R2: Bucket locks](https://developers.cloudflare.com/r2/buckets/bucket-locks/).

**What a script nonce does.** Cross-site scripting means that an attacker gets their own text into our page, and the browser runs it as a script. React escapes text, but one mistake is enough. A Content-Security-Policy is a second wall: the server makes a random number for each response and writes it on its own `<script>` tags, and the browser runs only those. The attacker can't guess it. The price is that a page must be made for each request, because a page built in advance can't hold a number that doesn't exist yet. [MDN: Content Security Policy](https://developer.mozilla.org/en-US/docs/Web/HTTP/Guides/CSP).

**Closed by default inside the cluster.** Every pod can normally reach every other. If someone breaks into the web app, Redis without a password is one connection away. A network policy lists who may connect, and refuses the rest. The rules are applied by the same machine that starts the pods, and they arrive a little later than the pod does. A program that tries once in its first half second is refused, and one that tries again never notices. [Kubernetes: Network Policies](https://kubernetes.io/docs/concepts/services-networking/network-policies/).

**Someone outside has to look.** Monitoring that runs on the server can report everything except the death of the server. A check from another place is crude, late and necessary.

**Ask before counting.** The session cookie is needed to stay signed in, so nobody has to ask for it. An experiment's ID is useful only to us, so we ask first. An honest question has two answers that are equally easy, and the site works the same after either. Then "no" also has to mean something for the past: the ID is cut off from what it did. We keep the anonymous row, because deleting it would change a result that was already final. [ICO: Cookies and similar technologies](https://ico.org.uk/for-organisations/direct-marketing-and-privacy-and-electronic-communications/guide-to-pecr/cookies-and-similar-technologies/).

## Interview notes

Written when the spec is Done.

## Further reading

- [Next.js: Content Security Policy](https://nextjs.org/docs/15/app/guides/content-security-policy): how the nonce travels from the middleware to the scripts.
- [Google SRE Book: Data Integrity](https://sre.google/sre-book/data-integrity/): why the goal is restores, and backups are only the means.
- [Kubernetes: Node-pressure Eviction](https://kubernetes.io/docs/concepts/scheduling-eviction/node-pressure-eviction/): who is stopped first when a server runs out of memory.
