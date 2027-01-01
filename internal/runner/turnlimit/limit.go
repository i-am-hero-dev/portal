// Package turnlimit ends the turn of an orchestrator that takes too long or gives no sign
// of life. The workflow of the run and the wake of the project both call it, so that one
// decision holds for both and either is enough.
package turnlimit

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
)

// Runs writes the two steps. Both writes hold only while the run is as it was seen, see
// runner.RunStorage.
type Runs interface {
	StopOverdue(ctx context.Context, seen *model.Run, now time.Time) (bool, error)
	CloseOverdue(ctx context.Context, seen *model.Run, reason string, now time.Time) (bool, error)
	Set(ctx context.Context, tenantID string, id bson.ObjectID, set bson.D) error
}

// Tokens takes the access of a run away.
type Tokens interface {
	RevokeRun(ctx context.Context, tenantID, runID string, at time.Time) error
}

// Claims frees the tasks that a run claimed.
type Claims interface {
	ReleaseRunClaims(ctx context.Context, r *model.Run) error
}

// Limit checks one run at a time.
type Limit struct {
	Runs     Runs
	Tokens   Tokens                                  // nil = there are none
	Claims   Claims                                  // nil = claims wait for their lease
	Announce func(ctx context.Context, r *model.Run) // tells open pages that the run changed
	Now      func() time.Time
}

// Did is what a check changed; the zero value is nothing.
type Did struct {
	// Why the run was asked to stop, or was closed.
	Why string
	// Closed: the run is over and its place is free.
	Closed bool
	// Claims is why its claims were not freed: they end with their lease.
	Claims error
}

// Check asks the computer of r to end a turn that hangs. When that, or the Stop of a
// person, is not answered in time, it closes the run without its computer.
func (l *Limit) Check(ctx context.Context, r *model.Run) (Did, error) {
	if r.Orchestrator == nil {
		return Did{}, nil
	}
	now := l.Now()
	if why := r.WhyClosed(now); why != "" {
		return l.end(ctx, r, why, now)
	}
	silent := r.Silent(now)
	if r.Orchestrator.OverdueAt != nil || !silent && !r.Overdue(now) {
		return Did{}, nil
	}
	stopped, err := l.Runs.StopOverdue(ctx, r, now)
	if err != nil || !stopped {
		return Did{}, err
	}
	r.CancelRequested = true
	l.Announce(ctx, r)
	if silent {
		return Did{Why: model.OrchestratorSilent}, nil
	}
	return Did{Why: r.WhyTimedOut()}, nil
}

// end revokes first: a retry after a failed revoke still sees a live run, and one that
// cannot be closed any more was asked to stop anyway.
func (l *Limit) end(ctx context.Context, r *model.Run, why string, now time.Time) (Did, error) {
	if l.Tokens != nil && r.TokenState == model.TokenIssued {
		if err := l.Tokens.RevokeRun(ctx, r.TenantID, r.ID.Hex(), now); err != nil {
			return Did{}, fmt.Errorf("revoke run token: %w", err)
		}
		if err := l.Runs.Set(ctx, r.TenantID, r.ID, bson.D{{Key: "tokenState", Value: model.TokenRevoked}}); err != nil {
			return Did{}, fmt.Errorf("record token revoked: %w", err)
		}
	}
	closed, err := l.Runs.CloseOverdue(ctx, r, why, now)
	if err != nil || !closed {
		return Did{}, err
	}
	did := Did{Why: why, Closed: true}
	if l.Claims != nil && r.Mode == model.ModeAuto {
		did.Claims = l.Claims.ReleaseRunClaims(ctx, r)
	}
	l.Announce(ctx, r)
	return did, nil
}
