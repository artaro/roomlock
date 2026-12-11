package auth

import (
	"context"
	"time"
)

// Principal is the signed-in user of a request, set by RequireAuth (R10).
type Principal struct {
	UserID    int64
	Email     string
	Role      string
	CreatedAt time.Time
}

type principalKey struct{}

// WithPrincipal returns ctx carrying p.
func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}

// PrincipalFromContext returns the request's Principal, if RequireAuth set one.
func PrincipalFromContext(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(principalKey{}).(Principal)
	return p, ok
}

// Service is everything the HTTP layer needs for accounts: the Postgres
// repository and the password hasher.
type Service struct {
	*Repository
	*Hasher
}
