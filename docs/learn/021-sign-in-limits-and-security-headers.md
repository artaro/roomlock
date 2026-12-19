# 021: Sign-in limits and security headers, learning notes

The contract is [spec 021](../specs/021-sign-in-limits-and-security-headers.md). This file explains the ideas behind it.

## Concepts

**Token bucket.** A rate limiter that gives each client a bucket of tokens. Every request takes one token, and a request that finds the bucket empty is refused. Tokens flow back in at a fixed rate up to the bucket's size. The size decides how big a burst may be (10 sign-ins in a row), and the refill rate decides the long-run average (1 per minute). Unlike "at most 10 per clock minute", a bucket has no edge at :00 where a client can send 10 at 0:59 and 10 more at 1:00. [Token bucket (Wikipedia)](https://en.wikipedia.org/wiki/Token_bucket), [Traefik's RateLimit middleware](https://doc.traefik.io/traefik/middlewares/http/ratelimit/).

**How a visitor's address gets lost.** A Kubernetes `LoadBalancer` service with `externalTrafficPolicy: Cluster` may send a connection to a pod on another node. To make the reply come back the same way, the node rewrites the connection's source address to its own (source NAT), so the pod sees a cluster address instead of the visitor's. `externalTrafficPolicy: Local` only sends a connection to pods on the node it arrived at, so no rewrite is needed and the visitor's address survives. Anything that limits or logs by address needs this first, or every visitor looks like the same client. [Preserving the client source IP (Kubernetes)](https://kubernetes.io/docs/tasks/access-application-cluster/create-external-load-balancer/#preserving-the-client-source-ip), [k3s networking services](https://docs.k3s.io/networking/networking-services).

**Why the limit ignores `X-Forwarded-For`.** A proxy adds `X-Forwarded-For` to tell the app who the client was, but a client can send that header too, with any value. A limit keyed on it could be dodged by sending a new fake address with every request. Traefik is the first hop here, so the connection's own remote address is the one value a client can't fake.

**Security headers.** Each one turns off a browser behaviour the site doesn't need:

- `X-Frame-Options: DENY` and `Content-Security-Policy: frame-ancestors 'none'` stop other sites from showing a page inside a frame, which is how clickjacking hides a real "Pay" button under a fake one. The second is the modern form; the first covers older browsers. [OWASP clickjacking cheat sheet](https://cheatsheetseries.owasp.org/cheatsheets/Clickjacking_Defense_Cheat_Sheet.html).
- `X-Content-Type-Options: nosniff` makes the browser trust the declared content type instead of guessing, so an uploaded or injected file can't be run as a script.
- `Referrer-Policy: strict-origin-when-cross-origin` sends only the site's origin, not the full URL with its query string, when a link leaves the site.
- `Permissions-Policy` turns off the camera, the microphone and geolocation, which Roomlock never uses, so injected code can't ask for them either.

## Interview notes

Written when the spec is Done.

## Further reading

- [MDN: HTTP headers for security](https://developer.mozilla.org/en-US/docs/Web/HTTP/Headers#security)
- [OWASP: Blocking brute force attacks](https://owasp.org/www-community/controls/Blocking_Brute_Force_Attacks)
