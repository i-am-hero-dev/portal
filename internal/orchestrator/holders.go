package orchestrator

import (
	"context"
	"time"
)

// Holder is what the sessions that a claim is of do now.
type Holder struct {
	// Sessions are the open ones, none when nobody can tell whose claim it is.
	Sessions []string
	// BusyIn is one of them that works on a task which does not wait, "" for none.
	BusyIn string
}

// Holders finds the sessions behind the actor id of a claim of the tenant in ctx.
type Holders interface {
	Holder(ctx context.Context, actorID string, at time.Time) (*Holder, error)
}
