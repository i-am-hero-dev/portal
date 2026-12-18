// Package demomode holds what every layer needs to know about the shared demo
// (HERO-259): the fixed identity of the demo account, the hourly reset clock,
// the "this request comes from a demo session" flag and the list of routes a
// demo session may not use.
//
// It is a leaf package (no imports from internal/) on purpose: the session
// guard sets the flag, the layout reads it for the banner, the auth service
// refuses the demo address, and the demo domain package builds on it, so none
// of them has to import the others.
package demomode

import (
	"context"
	"time"
)

// Identity of the one shared demo account. The id is fixed (the ASCII bytes
// "demo" plus a counter) so the account keeps its tenant across hourly
// resets and demo sessions stay valid while the data is rebuilt.
const (
	// UserID is both the user id and the tenant id (one tenant per user).
	UserID = "64656d6f0000000000000001"
	// Email uses the reserved .invalid TLD (RFC 2606): nobody can own it, a
	// mail to it can never be delivered, and the auth service refuses to
	// send a sign-in link to it anyway.
	Email       = "demo@demo.iamhero.invalid"
	DisplayName = "Demo visitor"
	// Method is how a demo session is recorded in usersession ("method").
	Method = "demo"
)

// SessionLifetime is how long a demo sign-in lasts at most. Short on
// purpose: the account is shared and public, and a visitor who comes back
// tomorrow should start from a fresh session.
const SessionLifetime = 8 * time.Hour

// ResetEvery is the interval of the data reset; resets run at the top of
// every UTC hour.
const ResetEvery = time.Hour

// NextReset returns the next top of the hour after now (UTC). It is the time
// the banner shows; the Temporal schedule fires on the same boundary.
func NextReset(now time.Time) time.Time {
	return now.UTC().Truncate(ResetEvery).Add(ResetEvery)
}

type ctxKey struct{}

// With returns ctx marked as coming from a demo session. The session guard
// sets it for every request whose session record has Method == Method.
func With(ctx context.Context) context.Context {
	return context.WithValue(ctx, ctxKey{}, true)
}

// Active reports whether ctx belongs to a demo session.
func Active(ctx context.Context) bool {
	v, _ := ctx.Value(ctxKey{}).(bool)
	return v
}
