package usersession

import (
	"context"
	"time"

	"iamhero.dev/pkg/tenant"
)

type infoKey struct{}

// Info describes the session that made the request (set by the guard).
type Info struct {
	RowID     string
	ExpiresAt time.Time
	// Areas is the session's area limit; empty means all areas.
	Areas []string
	// Demo marks a session of the shared demo account (HERO-259). The rate
	// limiter keys such a session by RowID, because every visitor shares
	// one user.
	Demo bool
}

// WithInfo returns ctx carrying the session's Info.
func WithInfo(ctx context.Context, i *Info) context.Context {
	return context.WithValue(ctx, infoKey{}, i)
}

// InfoFrom returns the session Info, nil for requests without a recorded
// session (bearer tokens, legacy sessions).
func InfoFrom(ctx context.Context) *Info {
	i, _ := ctx.Value(infoKey{}).(*Info)
	return i
}

// ctxWithTenant sets the tenant for storage calls made outside an
// authenticated request (logout runs before tenant injection matters).
func ctxWithTenant(ctx context.Context, userID string) context.Context {
	return tenant.Set(ctx, userID)
}
