package temporal

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/activity"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/turnlimit"
)

// OnEnd sets what is told that a run is over, however it ended: every change of
// a run brings its workflow here. It can be told twice, and is told again after
// an error.
func (a *Activities) OnEnd(f func(ctx context.Context, tenantID string, id bson.ObjectID) error) {
	a.ended = f
}

// Check looks whether the run is over or has to be ended.
func (a *Activities) Check(ctx context.Context, in Input) (CheckResult, error) {
	res, err := a.look(ctx, in)
	if err != nil || !res.Over || a.ended == nil {
		return res, err
	}
	id, err := bson.ObjectIDFromHex(in.RunID)
	if err != nil {
		return res, nil //nolint:nilerr // no run has this id
	}
	return res, a.ended(ctx, in.TenantID, id)
}

// abandoned says why a run ends where any other waits for a person. That of an
// orchestrator, or the review of an epic, has no work to save, and while it is
// live no other can start: it ends at once. A run that an orchestrator started
// ends when nobody came in time.
func abandoned(r *model.Run, now time.Time) string {
	if r.Orchestrator != nil || r.ReviewsEpic() {
		return lost(r)
	}
	if by := r.GiveUpAt(); by.IsZero() || now.Before(by) {
		return ""
	}
	return fmt.Sprintf("%s, and nobody came within %d minutes", lost(r), int(model.AnswerTime.Minutes()))
}

// dateLoss starts the time of a run that was lost before the hub kept it: now,
// once. Without a time it would wait, and hold its place, for good.
func (a *Activities) dateLoss(ctx context.Context, r *model.Run) error {
	if !r.LostUndated() {
		return nil
	}
	now := a.timeFn()
	if _, err := a.runs.SetIfLive(ctx, r.TenantID, r.ID, bson.D{{Key: model.LostAtField, Value: now}}); err != nil {
		return fmt.Errorf("record when the run was lost: %w", err)
	}
	r.LostAt = &now
	a.announce(ctx, r)
	return nil
}

func lost(r *model.Run) string {
	if r.State == model.RunExited {
		return ""
	}
	if r.State == model.RunOffline {
		return "its computer went away"
	}
	if r.KeeperIssue == model.KeeperLost {
		return "its runner lost contact with the agent"
	}
	if model.RecoveryReason(r.KeeperIssue) != "" {
		return "its agent process stopped"
	}
	return ""
}

// limitTurn ends the turn of an orchestrator that hangs, by the same decision as the wake
// of its project.
func (a *Activities) limitTurn(ctx context.Context, r *model.Run) (closed bool, err error) {
	limit := &turnlimit.Limit{Runs: a.runs, Tokens: a.tokens, Claims: a.claims, Announce: a.announce, Now: a.timeFn}
	did, err := limit.Check(ctx, r)
	if err != nil {
		return false, err
	}
	if did.Why != "" {
		activity.GetLogger(ctx).Warn("orchestrator run hangs", "run", r.ID.Hex(), "reason", did.Why, "closed", did.Closed)
	}
	if did.Claims != nil {
		activity.GetLogger(ctx).Warn("release the run's claims", "run", r.ID.Hex(), "error", did.Claims.Error())
	}
	return did.Closed, nil
}

// fail ends a live run that cannot go on.
func (a *Activities) fail(ctx context.Context, r *model.Run, reason string) (CheckResult, error) {
	now := a.timeFn()
	// The agent of a run that stopped answering must not keep its token.
	// Revoke first: a retry after a failed revoke still sees a live run.
	if a.tokens != nil && r.TokenState == model.TokenIssued {
		if err := a.tokens.RevokeRun(ctx, r.TenantID, r.ID.Hex(), now); err != nil {
			return CheckResult{}, fmt.Errorf("revoke run token: %w", err)
		}
		if err := a.runs.Set(ctx, r.TenantID, r.ID, bson.D{{Key: "tokenState", Value: model.TokenRevoked}}); err != nil {
			return CheckResult{}, fmt.Errorf("record token revoked: %w", err)
		}
	}
	if _, err := a.runs.FailLive(ctx, r.TenantID, r.ID, reason, now); err != nil {
		return CheckResult{}, fmt.Errorf("fail run: %w", err)
	}
	if a.claims != nil && r.Mode == model.ModeAuto {
		if err := a.claims.ReleaseRunClaims(ctx, r); err != nil {
			activity.GetLogger(ctx).Warn("release the run's claims", "run", r.ID.Hex(), "error", err.Error())
		}
	}
	a.announce(ctx, r)
	activity.GetLogger(ctx).Info("run failed by deadline", "run", r.ID.Hex(), "reason", reason)
	return CheckResult{Over: true}, nil
}
