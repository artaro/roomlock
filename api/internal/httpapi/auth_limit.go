package httpapi

import (
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"time"

	"github.com/artaro/roomlock/api/internal/ratelimit"
)

// NewSignInLimit is spec 021 R4: 10 sign-ins in a burst, then one a minute.
func NewSignInLimit() *ratelimit.Limiter { return ratelimit.New(time.Minute, 10) }

// NewSignUpLimit is spec 021 R5: 5 sign-ups in a burst, then one every 12 minutes.
func NewSignUpLimit() *ratelimit.Limiter { return ratelimit.New(12*time.Minute, 5) }

// NewExposureLimit is spec 016 R6: 20 exposures in a burst, then one every 5 minutes.
func NewExposureLimit() *ratelimit.Limiter { return ratelimit.New(5*time.Minute, 20) }

// limit answers 429 once a client's bucket in l is empty, before the handler
// reads the body or hashes a password. A nil l means no limit, for tests about
// other things; cmd/api always sets every limiter.
func limit(l *ratelimit.Limiter, now func() time.Time) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		if l == nil {
			return next
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ok, wait := l.Allow(clientKey(r), now())
			if !ok {
				seconds := (wait + time.Second - 1) / time.Second // rounded up, so never 0
				w.Header().Set("Retry-After", strconv.Itoa(int(seconds)))
				writeError(w, http.StatusTooManyRequests, "too_many_requests", nil)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// clientKey says whose bucket a request counts against (spec 021 R7). It is
// the visitor's address, which Traefik writes into X-Real-Ip and Next.js passes
// on. Without exactly one valid address there, it is the connection's own, so
// dropping the header never buys a fresh bucket.
func clientKey(r *http.Request) string {
	if v := r.Header.Values("X-Real-Ip"); len(v) == 1 {
		if addr, err := netip.ParseAddr(v[0]); err == nil {
			return addressKey(addr)
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		return addressKey(addr)
	}
	return host
}

// addressKey keeps an IPv4 address whole and cuts IPv6 to its /64, because one
// subscriber usually holds a whole /64.
func addressKey(addr netip.Addr) string {
	addr = addr.Unmap() // ::ffff:203.0.113.7 is that IPv4 address
	if addr.Is4() {
		return addr.String()
	}
	return netip.PrefixFrom(addr.WithZone(""), 64).Masked().String()
}
