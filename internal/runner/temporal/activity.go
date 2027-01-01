package temporal

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/worker"

	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/live"
	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/utc"
)

// TokenRevoker revokes a run's MCP tokens (apitoken storage; the tenant is
// explicit because an activity has no session).
type TokenRevoker interface {
	RevokeRun(ctx context.Context, tenantID, runID string, at time.Time) error
}

// Publisher tells the hub that a run changed (Watermill over Redis).
type Publisher interface {
	Publish(ctx context.Context, e *eventmodel.Event) error
}

// Activities hold the run check.
type Activities struct {
	runs    runner.RunStorage
	tokens  TokenRevoker                                                       // nil = no tokens to revoke
	claims  ClaimReleaser                                                      // nil = claims wait for their lease
	pub     Publisher                                                          // nil = open pages learn on their own
	waiting WaitingNotifier                                                    // nil = no waiting push
	goals   GoalRefresher                                                      // nil = goals change only with their task
	ended   func(ctx context.Context, tenantID string, id bson.ObjectID) error // see OnEnd
	timeFn  func() time.Time
	// machines is optional, see SetMachines.
	machines Machines
}

// ClaimReleaser frees the claims an ended run's tokens held.
type ClaimReleaser interface {
	ReleaseRunClaims(ctx context.Context, r *model.Run) error
}

// SetClaimReleaser makes a run failed by its deadline free its claims too:
// before, only a run ended through the run service did.
func (a *Activities) SetClaimReleaser(c ClaimReleaser) { a.claims = c }

// SetPublisher makes the activities announce the runs they change, so open
// task pages and the review badge update.
func (a *Activities) SetPublisher(p Publisher) { a.pub = p }

// announce publishes task.run.changed; a lost event only delays a page.
func (a *Activities) announce(ctx context.Context, r *model.Run) {
	if a.pub == nil {
		return
	}
	e, err := eventmodel.NewEvent(live.RunChangedTopic, r.TenantID, "runner-workflow", map[string]string{"taskID": r.TaskID.Hex()})
	if err == nil {
		err = a.pub.Publish(ctx, e)
	}
	if err != nil {
		activity.GetLogger(ctx).Warn("announce run change", "run", r.ID.Hex(), "error", err.Error())
	}
}

// NewActivities creates the activities.
func NewActivities(runs runner.RunStorage, tokens TokenRevoker) *Activities {
	return &Activities{runs: runs, tokens: tokens, timeFn: utc.DefaultTimeFn()}
}

// Register registers the activities on a worker.
func (a *Activities) Register(w worker.Registry) {
	w.RegisterActivityWithOptions(a.Check, activityOpts())
	w.RegisterActivityWithOptions(a.NotifyWaiting, activityOptsFor(NotifyWaitingActivityName))
}

// look processes lease expiry and deadlines before attempting a hosted
// stop, so a broken task lookup cannot delay fencing a lost runner.
func (a *Activities) look(ctx context.Context, in Input) (CheckResult, error) {
	id, err := bson.ObjectIDFromHex(in.RunID)
	if err != nil {
		return CheckResult{Over: true}, nil //nolint:nilerr // a bad id can never become valid: stop the workflow
	}
	r, err := a.runs.Get(ctx, in.TenantID, id)
	if errors.Is(err, runner.ErrRunNotFound) {
		return CheckResult{Over: true}, nil
	}
	if err != nil {
		return CheckResult{}, err
	}
	if !model.IsLive(r.State) {
		return CheckResult{Over: true}, a.reconcileTaskStop(ctx, r)
	}
	if err = a.dateLoss(ctx, r); err != nil {
		return CheckResult{}, err
	}
	if why := abandoned(r, a.timeFn()); why != "" {
		return a.fail(ctx, r, why)
	}
	closed, err := a.limitTurn(ctx, r)
	if err != nil || closed {
		return CheckResult{Over: closed}, err
	}
	if r.State == model.RunOffline {
		res, e := a.cleanOffline(ctx, r)
		if e != nil || res.Over {
			return res, e
		}
		return a.checkStop(ctx, r)
	}
	if r.KeeperSession && r.State != model.RunExited {
		now := a.timeFn()
		if r.LastBeatAt != nil && !now.Before(r.LastBeatAt.Add(model.ReadoptionTimeout)) {
			changed, expireErr := a.runs.ExpireKeeper(ctx, r, now)
			if changed {
				r.State = model.RunOffline
				r.LeaseEpoch++
				if why := abandoned(r, a.timeFn()); why != "" {
					return a.fail(ctx, r, why)
				}
				a.announce(ctx, r)
				return a.cleanOffline(ctx, r)
			}
			return CheckResult{}, expireErr
		}
		return a.checkStop(ctx, r)
	}
	if Unconfirmed(r, a.timeFn()) {
		return CheckResult{}, a.requeue(ctx, in, id, r)
	}
	reason := Overdue(r, a.timeFn())
	if reason == "" {
		return a.checkStop(ctx, r)
	}
	return a.fail(ctx, r, a.untaken(ctx, r, reason))
}

// Unconfirmed: leased, but its runner never reported on it within
// LeaseAckTimeout.
func Unconfirmed(r *model.Run, now time.Time) bool {
	return r.State == model.RunPreparing && !r.Confirmed && r.LastBeatAt != nil && now.Sub(*r.LastBeatAt) > LeaseAckTimeout
}

// requeue puts an unconfirmed lease back in the queue for any runner, so a
// run is not lost to a runner that died while taking it. Its MCP token (if
// any) is revoked first; the next lease mints a new one. A late report of
// the old runner no longer matches (UpdateByRunner filters on runnerID).
//
// The requeue itself is one conditional update: still preparing, still
// unconfirmed, still that runner. A first report that lands meanwhile wins
// and nothing happens (no double start, no revoked token
// of a live run). The token is revoked only after the requeue happened.
func (a *Activities) requeue(ctx context.Context, in Input, id bson.ObjectID, r *model.Run) error {
	now := a.timeFn()
	set := bson.D{
		{Key: "state", Value: model.RunQueued},
		{Key: "runnerID", Value: nil},
		{Key: "runnerName", Value: ""},
		{Key: "lastBeatAt", Value: nil},
		{Key: "tokenState", Value: ""},
		{Key: "updatedAt", Value: now},
		{Key: "reason", Value: "requeued: " + r.RunnerName + " took it but never answered"},
	}
	ok, err := a.runs.RequeueIfUnconfirmed(ctx, in.TenantID, id, r.RunnerID, r.LeaseEpoch, set)
	if err != nil {
		return fmt.Errorf("requeue run: %w", err)
	}
	if !ok {
		return nil // the runner answered in time after all
	}
	if a.tokens != nil {
		if err := a.tokens.RevokeRun(ctx, in.TenantID, in.RunID, now); err != nil {
			return fmt.Errorf("revoke run token: %w", err)
		}
	}
	a.announce(ctx, r)
	activity.GetLogger(ctx).Info("unconfirmed lease requeued", "run", in.RunID, "runner", r.RunnerName)
	return nil
}

func activityOpts() activity.RegisterOptions {
	return activity.RegisterOptions{Name: CheckActivityName}
}

// activityOptsFor names an activity registration (used for the waiting push).
func activityOptsFor(name string) activity.RegisterOptions {
	return activity.RegisterOptions{Name: name}
}

// cleanOffline runs after the expiry CAS and on retries. Revoking before
// that CAS could kill a healthy runner that just renewed its lease.
func (a *Activities) cleanOffline(ctx context.Context, r *model.Run) (CheckResult, error) {
	var set bson.D
	if r.TokenState == model.TokenIssued && a.tokens != nil {
		if err := a.tokens.RevokeRun(ctx, r.TenantID, r.ID.Hex(), a.timeFn()); err != nil {
			return CheckResult{}, fmt.Errorf("revoke offline token: %w", err)
		}
		if a.claims != nil && r.Mode == model.ModeAuto {
			if err := a.claims.ReleaseRunClaims(ctx, r); err != nil {
				return CheckResult{}, fmt.Errorf("release offline claims: %w", err)
			}
		}
		set = append(set, bson.E{Key: "tokenState", Value: model.TokenRevoked})
	}
	// Stop may have set this flag just before the deadline check.
	if r.CancelRequested {
		set = append(set, bson.E{Key: "state", Value: model.RunCancelled}, bson.E{Key: "reason", Value: "stopped while runner offline"}, bson.E{Key: "updatedAt", Value: a.timeFn()})
	}
	if len(set) == 0 {
		return CheckResult{}, nil
	}
	changed, err := a.runs.SetIfOffline(ctx, r, set)
	if changed && r.CancelRequested {
		a.announce(ctx, r)
	}
	return CheckResult{Over: changed && r.CancelRequested}, err
}
