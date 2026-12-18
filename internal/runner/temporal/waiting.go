package temporal

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"

	"iamhero.dev/internal/runner/model"
)

// NotifyWaitingActivityName is the activity that sends "an agent is waiting
// for you" (HERO-235).
const NotifyWaitingActivityName = "runner.notify-waiting"

// waitingPushVersion guards the new workflow branch: workflows already
// running when it shipped replay their old history without it.
const waitingPushVersion = "waiting-push"

// waitingPushGap is the least time between two pushes of one run. A runner
// whose terminal flaps between running and waiting must not buzz the phone
// every few seconds; the owner has already been told.
const waitingPushGap = 2 * time.Minute

// WaitingNotifier tells the owner a run is waiting. It returns an error only
// when nothing was sent and a retry makes sense (the device list could not be
// read); a failing push service is its own business.
type WaitingNotifier interface {
	AgentWaiting(ctx context.Context, tenantID, runID, agent, taskKey, title string) error
}

// SetWaitingNotifier turns on the waiting push; without it the activity does nothing.
func (a *Activities) SetWaitingNotifier(n WaitingNotifier) { a.waiting = n }

// NotifyWaiting pushes once per waiting transition. Idempotent: it claims the
// transition in the run record (ClaimWaitingPush, an atomic conditional
// update) before sending, so a retried activity, a duplicated signal or two
// racing signals send at most one push. A send that could not even start
// releases the claim so the retry can run.
func (a *Activities) NotifyWaiting(ctx context.Context, in Input) error {
	if a.waiting == nil {
		return nil // push is off
	}
	id, err := bson.ObjectIDFromHex(in.RunID)
	if err != nil {
		return temporal.NewNonRetryableApplicationError("bad run id", "BadInput", err)
	}
	r, err := a.runs.Get(ctx, in.TenantID, id)
	if err != nil {
		return nil //nolint:nilerr // a run that is gone has nobody to wait for
	}
	if r.State != model.RunWaiting || r.WaitingAt == nil {
		return nil // the owner already answered: the news is stale
	}
	if r.PushedWaitingAt != nil && r.WaitingAt.Sub(*r.PushedWaitingAt) < waitingPushGap {
		return nil // flapping: the last push is recent enough
	}
	claimed, err := a.runs.ClaimWaitingPush(ctx, in.TenantID, id)
	if err != nil {
		return fmt.Errorf("claim waiting push: %w", err)
	}
	if !claimed {
		return nil // another activity already announced this transition
	}
	if err := a.waiting.AgentWaiting(ctx, in.TenantID, in.RunID, r.RunnerName, r.TaskKey, r.Title); err != nil {
		if rerr := a.runs.ReleaseWaitingPush(ctx, in.TenantID, id); rerr != nil {
			activity.GetLogger(ctx).Warn("release waiting push claim", "run", in.RunID, "error", rerr.Error())
		}
		return fmt.Errorf("notify waiting: %w", err)
	}
	return nil
}
