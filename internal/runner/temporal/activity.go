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
	tokens  TokenRevoker    // nil = no tokens to revoke
	claims  ClaimReleaser   // nil = claims wait for their lease (HERO-288)
	pub     Publisher       // nil = open pages learn on their own
	waiting WaitingNotifier // nil = no waiting push (HERO-235)
	timeFn  func() time.Time
}

// ClaimReleaser frees the claims an ended run's tokens held (HERO-288).
type ClaimReleaser interface {
	ReleaseRunClaims(ctx context.Context, r *model.Run) error
}

// SetClaimReleaser makes a run failed by its deadline free its claims too:
// before, only a run ended through the run service did (HERO-288 review).
func (a *Activities) SetClaimReleaser(c ClaimReleaser) { a.claims = c }

// SetPublisher makes the activities announce the runs they change, so open
// task pages and the review badge update (HERO-160 review).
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

// Check ends the run when its deadline passed. Idempotent: it only reads
// the run and, at most, moves a live run to failed (SetIfLive), so a retry
// or a check after the run ended changes nothing.
func (a *Activities) Check(ctx context.Context, in Input) (CheckResult, error) {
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
		return CheckResult{Over: true}, nil
	}
	if Unconfirmed(r, a.timeFn()) {
		return CheckResult{}, a.requeue(ctx, in, id, r)
	}
	reason := Overdue(r, a.timeFn())
	if reason == "" {
		return CheckResult{}, nil
	}
	now := a.timeFn()
	set := bson.D{{Key: "state", Value: model.RunFailed}, {Key: "reason", Value: reason}, {Key: "updatedAt", Value: now}}
	// The agent of a run that stopped answering must not keep its token.
	// Revoke first: a retry after a failed revoke still sees a live run.
	if a.tokens != nil && r.TokenState == model.TokenIssued {
		if err := a.tokens.RevokeRun(ctx, in.TenantID, in.RunID, now); err != nil {
			return CheckResult{}, fmt.Errorf("revoke run token: %w", err)
		}
		if err := a.runs.Set(ctx, in.TenantID, id, bson.D{{Key: "tokenState", Value: model.TokenRevoked}}); err != nil {
			return CheckResult{}, fmt.Errorf("record token revoked: %w", err)
		}
	}
	if _, err := a.runs.SetIfLive(ctx, in.TenantID, id, set); err != nil {
		return CheckResult{}, fmt.Errorf("fail run: %w", err)
	}
	if a.claims != nil && r.Mode == model.ModeAuto {
		if err := a.claims.ReleaseRunClaims(ctx, r); err != nil {
			activity.GetLogger(ctx).Warn("release the run's claims", "run", in.RunID, "error", err.Error())
		}
	}
	a.announce(ctx, r)
	activity.GetLogger(ctx).Info("run failed by deadline", "run", in.RunID, "reason", reason)
	return CheckResult{Over: true}, nil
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
// and nothing happens (HERO-180 review: no double start, no revoked token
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
	ok, err := a.runs.RequeueIfUnconfirmed(ctx, in.TenantID, id, r.RunnerID, set)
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

// Overdue returns why a live run is past its deadline, or "".
func Overdue(r *model.Run, now time.Time) string {
	switch r.State {
	case model.RunQueued:
		if now.Sub(r.CreatedAt) > LeaseTimeout {
			return "no runner took it within 10 minutes (is a machine online?)"
		}
	case model.RunPreparing, model.RunRunning, model.RunWaiting:
		if r.LastBeatAt == nil || now.Sub(*r.LastBeatAt) > BeatTimeout {
			return "the runner stopped answering (no heartbeat for 90 s)"
		}
	case model.RunExited:
		if now.Sub(r.UpdatedAt) > CleanupTimeout {
			return "the runner did not report cleanup within 10 minutes"
		}
	}
	return ""
}

func activityOpts() activity.RegisterOptions {
	return activity.RegisterOptions{Name: CheckActivityName}
}

// activityOptsFor names an activity registration (used for the waiting push).
func activityOptsFor(name string) activity.RegisterOptions {
	return activity.RegisterOptions{Name: name}
}
