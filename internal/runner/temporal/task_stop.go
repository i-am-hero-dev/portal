package temporal

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/activity"

	"iamhero.dev/internal/runner/model"
)

// stopTimeout bounds one stop attempt, and the write that counts it.
const stopTimeout = 3 * time.Second

// Each run already has a durable Temporal check. Retry independently of
// the request, including when Mongo committed the stop but revocation failed.
func (a *Activities) reconcileTaskStop(ctx context.Context, r *model.Run) error {
	if !r.KeeperSession {
		return nil
	}
	if !r.TaskStop && model.IsLive(r.State) {
		stopped, err := a.runs.ReconcileHostedStop(ctx, r)
		if err != nil {
			return fmt.Errorf("reconcile hosted stop: %w", err)
		}
		if stopped == nil {
			return nil
		}
		*r = *stopped
	}
	if err := a.endIgnoredStop(ctx, r); err != nil {
		return err
	}
	if r.State == model.RunOffline || !r.TaskStop || r.TokenState != model.TokenIssued || a.tokens == nil {
		return nil
	}
	if err := a.tokens.RevokeRun(ctx, r.TenantID, r.ID.Hex(), a.timeFn()); err != nil {
		return fmt.Errorf("revoke stopped session: %w", err)
	}
	if a.claims != nil {
		if err := a.claims.ReleaseRunClaims(ctx, r); err != nil {
			return fmt.Errorf("release stopped session claims: %w", err)
		}
	}
	if err := a.runs.Set(ctx, r.TenantID, r.ID, bson.D{{Key: "tokenState", Value: model.TokenRevoked}}); err != nil {
		return err
	}
	r.TokenState = model.TokenRevoked
	return nil
}

// endIgnoredStop ends a stopped session that did not take its interrupt in
// time. It comes before the token: a failed revocation must not delay it.
func (a *Activities) endIgnoredStop(ctx context.Context, r *model.Run) error {
	now := a.timeFn()
	if model.IsLive(r.State) && r.TaskStop && r.TaskStopAt == nil {
		// Stopped by an older version, which kept no time: it starts now.
		r.TaskStopAt = &now
		return a.runs.Set(ctx, r.TenantID, r.ID, bson.D{{Key: model.TaskStopAtField, Value: now}})
	}
	if !r.InterruptIgnored(now) {
		return nil
	}
	ended, err := a.runs.EndIgnoredStop(ctx, r, now)
	if err != nil || !ended {
		return err
	}
	r.CancelRequested = true
	activity.GetLogger(ctx).Info("session ignored its interrupt, its process is ended", "run", r.ID.Hex(), "task", r.TaskKey)
	a.announce(ctx, r)
	return nil
}

// One bounded attempt per live workflow tick. The next tick always reads
// the lease and evaluates deadlines again, even after a persistent error, so
// the error is logged and counted here instead of failing the activity.
func (a *Activities) checkStop(ctx context.Context, r *model.Run) (CheckResult, error) {
	call, cancel := context.WithTimeout(ctx, stopTimeout)
	defer cancel()
	err := a.reconcileTaskStop(call, r)
	failures := 0
	if err != nil {
		failures = r.StopFailures + 1
		activity.GetLogger(ctx).Warn("task stop failed, the next run check tries again",
			"run", r.ID.Hex(), "task", r.TaskKey, "attempt", failures, "error", err.Error())
	}
	a.countStopFailures(ctx, r, failures)
	a.refreshGoal(ctx, r)
	return CheckResult{}, nil
}

// countStopFailures stores the failures in a row on the run, where the task
// page and the watchdog's push read them. It has its own time limit: the
// failed attempt may have used up all of its own. A healthy run writes nothing.
func (a *Activities) countStopFailures(ctx context.Context, r *model.Run, failures int) {
	if failures == r.StopFailures {
		return
	}
	call, cancel := context.WithTimeout(ctx, stopTimeout)
	defer cancel()
	if err := a.runs.Set(call, r.TenantID, r.ID, bson.D{{Key: model.StopFailuresField, Value: failures}}); err != nil {
		activity.GetLogger(ctx).Warn("count task stop failures",
			"run", r.ID.Hex(), "task", r.TaskKey, "attempt", failures, "error", err.Error())
		return
	}
	shown := r.StopStuck()
	r.StopFailures = failures
	if r.StopStuck() != shown {
		a.announce(ctx, r)
	}
}
