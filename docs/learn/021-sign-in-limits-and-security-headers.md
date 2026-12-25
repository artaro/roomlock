# 021: Sign-in limits and security headers, learning notes

The contract is [spec 021](../specs/021-sign-in-limits-and-security-headers.md). This file explains the ideas behind it.

## Concepts

**Token bucket.** A rate limiter that gives each client a bucket of tokens. Every request takes one token, and a request that finds the bucket empty is refused. Tokens flow back in at a fixed rate up to the bucket's size. The size decides how big a burst may be (10 sign-ins in a row), and the refill rate decides the long-run average (1 per minute). Unlike "at most 10 per clock minute", a bucket has no edge at :00 where a client can send 10 at 0:59 and 10 more at 1:00. [Token bucket (Wikipedia)](https://en.wikipedia.org/wiki/Token_bucket), [Go's `golang.org/x/time/rate`](https://pkg.go.dev/golang.org/x/time/rate).

**How a visitor's address gets lost.** A Kubernetes `LoadBalancer` service with `externalTrafficPolicy: Cluster` may send a connection to a pod on another node. To make the reply come back the same way, the node rewrites the connection's source address to its own (source NAT), so the pod sees a cluster address instead of the visitor's. `externalTrafficPolicy: Local` only sends a connection to pods on the node it arrived at, so no rewrite is needed and the visitor's address survives. Anything that limits or logs by address needs this first, or every visitor looks like the same client. [Preserving the client source IP (Kubernetes)](https://kubernetes.io/docs/tasks/access-application-cluster/create-external-load-balancer/#preserving-the-client-source-ip), [k3s networking services](https://docs.k3s.io/networking/networking-services).

**Which forwarded header to trust.** A proxy adds `X-Forwarded-For` to tell the app who the client was, but a client can send that header too, with any value. A limit keyed on it could be dodged by sending a new fake address with every request. Traefik is the first hop here: unless it is told to trust a sender, it deletes any `X-Forwarded-For` and `X-Real-Ip` the client sent and writes its own from the connection's address. So the chain is Traefik (sets `X-Real-Ip`) to Next.js (passes it on unchanged) to the API (reads it), and the API can trust it only because nothing outside the cluster can reach the API directly. [Traefik forwarded headers](https://doc.traefik.io/traefik/routing/entrypoints/#forwarded-headers).

**Limit where every route meets.** A first draft of this spec limited `POST /login` at Traefik. The review found that Next.js runs a Server Action whichever page the `POST` is sent to, because the action is named by an ID in a header (or, for a form posted before JavaScript loads, in the body), not by the URL. A path rule guards one door of a building with several. The fix is to count where every route has to pass: here, the API endpoint that runs Argon2id. The same idea applies to any framework that routes by something other than the URL, such as GraphQL or RPC endpoints. [Next.js: Server Actions security](https://nextjs.org/docs/app/guides/data-security#mutating-data).

**Fail closed.** When the API can't find a usable `X-Real-Ip`, it counts the request under the connection's address instead of not counting it. A missing header then means "everyone shares one bucket" (a visible lockout) rather than "no limit" (a silent hole).

**Security headers.** Each one turns off a browser behaviour the site doesn't need:

- `X-Frame-Options: DENY` and `Content-Security-Policy: frame-ancestors 'none'` stop other sites from showing a page inside a frame, which is how clickjacking hides a real "Pay" button under a fake one. The second is the modern form; the first covers older browsers. [OWASP clickjacking cheat sheet](https://cheatsheetseries.owasp.org/cheatsheets/Clickjacking_Defense_Cheat_Sheet.html).
- `X-Content-Type-Options: nosniff` makes the browser trust the declared content type instead of guessing, so an uploaded or injected file can't be run as a script.
- `Referrer-Policy: strict-origin-when-cross-origin` sends only the site's origin, not the full URL with its query string, when a link leaves the site.
- `Permissions-Policy` turns off the camera, the microphone and geolocation, which Roomlock never uses, so injected code can't ask for them either.

## Interview notes

"My staging site was public, and anyone could send sign-in requests as fast as they liked. Each attempt hashes a password with Argon2id, about 30 ms of CPU on a 2-core server. So I gave each visitor a token bucket: 10 sign-ins in a burst, then one a minute.

"My first design put the limit in the proxy, on `POST /login`. The review showed that it could be bypassed. Next.js finds a Server Action by its ID, not by the URL, so the same sign-in could be sent to the home page and the rule would never see it. I moved the limit into the Go API, because every route to a sign-in ends there. It counts before reading the body or hashing anything, so a refused attempt costs the API almost nothing.

"A limit per visitor is only as good as the address it uses. Kubernetes was replacing every visitor's address with an internal one, so one script would have locked everybody out. I fixed that first, in its own PR, and checked it on the server before turning the limit on. I also check after every deploy that faking the address headers doesn't get you a new bucket.

"That check failed on its first run, and it had found a different bug. A wrong password showed 'Something went wrong'. A dependency update had moved the web image to Node 25 while CI still tested on Node 22, and on Node 25 a 401 broke inside Next.js. I went back to Node 22 and added a test that keeps the two versions the same."

**Questions to expect**

- **Why not lock the account after some wrong passwords?** Then anyone could lock you out by typing your email. A limit per address slows the attacker without touching the victim.
- **What about people who share an address, such as an office?** They share a bucket. Ten sign-ins in a burst is far more than one person needs, and the message says "from your network", so it explains itself.
- **What happens with two API servers?** Each would have its own buckets, so the real limit would double. The buckets would move to Redis, which the search cache already uses. The limits also reset on each deploy, which I accept on staging.
- **What if the address header is missing?** The request counts under the connection's address. That can lock out too many people, which you notice, instead of letting everyone through, which you don't.

## Further reading

- [MDN: HTTP headers for security](https://developer.mozilla.org/en-US/docs/Web/HTTP/Headers#security)
- [OWASP: Blocking brute force attacks](https://owasp.org/www-community/controls/Blocking_Brute_Force_Attacks)
