package tierpredict

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

const (
	// sweepAge leaves a new task to the prediction its creation started.
	sweepAge = 10 * time.Minute
	// stuckAfter is past the end of any prediction workflow, its retries included.
	stuckAfter = 30 * time.Minute
	// retryFirst and retryMax bound the wait after a failed run: it doubles
	// with every failure in a row.
	retryFirst = time.Hour
	retryMax   = 24 * time.Hour
	// maxRetries is how many times in a row a failed task is tried again by
	// itself. After that only a change of its text or tiers, or the owner, does.
	maxRetries = 5
	// sweepPage is how many tasks one read takes; sweepStarts is how many
	// predictions one pass starts, the next pass takes the rest.
	sweepPage   = 100
	sweepStarts = 40
)

// Unpredicted lists the open tasks of every tenant that have neither a
// predicted tier nor the owner's, created before the cutoff, in id order.
type Unpredicted interface {
	ListWithoutTier(ctx context.Context, after bson.ObjectID, before time.Time, limit int) ([]*taskmodel.Task, error)
}

// Sweeper predicts again for the open tasks that have no predicted tier: the
// start was lost, the run failed or got stuck, or what stood in the way (no
// default repo, no description) is gone. A nil Starter means prediction is off.
type Sweeper struct {
	Tasks   Unpredicted
	Store   Store
	Starter *Starter
	Log     *zap.Logger
}

// Run makes one pass. It can be repeated: a task whose run was just started has
// a fresh one and is left alone. A task that fails does not stop the others.
func (s *Sweeper) Run(ctx context.Context) error {
	if s.Starter == nil {
		return nil
	}
	ctx = tasktier.WithRenderMemo(ctx) // each project's repo is looked up once per pass
	before := utc.Now().Add(-sweepAge)
	var after bson.ObjectID
	var errs []error
	checked, started := 0, 0
	for started < sweepStarts {
		page, err := s.Tasks.ListWithoutTier(ctx, after, before, sweepPage)
		if err != nil {
			errs = append(errs, fmt.Errorf("list tasks without a tier: %w", err))
			break
		}
		for _, t := range page {
			if started == sweepStarts {
				break
			}
			after = t.ID
			checked++
			did, serr := s.one(ctx, t)
			if serr != nil {
				errs = append(errs, fmt.Errorf("task %s: %w", t.ID.Hex(), serr))
			}
			if did {
				started++
			}
		}
		if len(page) < sweepPage {
			break
		}
	}
	logctx.L(ctx, s.Log).Info("tier prediction sweep finished", zap.Int("checked", checked), zap.Int("started", started), zap.Int("failed", len(errs)))
	return errors.Join(errs...)
}

// one starts a prediction of t when it is due, and says whether it did.
func (s *Sweeper) one(ctx context.Context, t *taskmodel.Task) (bool, error) {
	ctx = actor.Set(tenant.Set(ctx, t.TenantID), actor.Actor{ID: "tier-predict", Type: actor.TypeSystem, Name: "tier-predict"})
	last, err := s.Store.Latest(ctx, t.ID.Hex())
	if err != nil && !errors.Is(err, ErrNoRun) {
		return false, fmt.Errorf("read the latest run: %w", err)
	}
	if err != nil {
		last = nil
	}
	active, err := s.Starter.tiers.Active(ctx, t.ProjectID)
	if err != nil {
		return false, fmt.Errorf("read tier set: %w", err)
	}
	if active.Reading && last != nil {
		return false, nil // the tiers are not known yet, which is no change of them
	}
	input := inputOf(t, active.Set)
	why, tries := due(t, last, input, utc.Now())
	switch why {
	case "":
		return false, nil
	case dueNoMore:
		_, err = s.Store.Move(ctx, last.TaskID, last.Gen, []string{StateRunning, StateApplying}, StateDropped, bson.D{{Key: "note", Value: "the prediction did not finish"}})
		return false, err
	}
	did, err := s.Starter.retry(ctx, t, tries, input)
	if did {
		logctx.L(ctx, s.Log).Info("tier prediction: tried again", zap.String("task", t.Key), zap.String("task_id", t.ID.Hex()),
			zap.String("why", why), zap.Int("tries", tries))
	}
	return did, err
}

// dueNoMore: the run is stuck and was the last try, so it only has to be ended.
const dueNoMore = "no_more"

// due says, in a fixed word for the log, why t is predicted again now, and how
// many failures in a row came before; "" = not now. last is the task's newest
// run, nil when there is none; input is what the model would read now.
func due(t *taskmodel.Task, last *Run, input string, now time.Time) (why string, tries int) {
	if last == nil {
		return "no_run", 0
	}
	age := now.Sub(last.StartedAt)
	switch last.State {
	case StateRunning, StateApplying:
		switch {
		case age <= stuckAfter:
			return "", 0
		case last.givenUp():
			return dueNoMore, 0
		}
		return "stuck", last.Tries + 1
	case StateSkipped:
		if last.Note != Skip(t) {
			return "reason_gone", 0
		}
	case StateApplied, StateDropped, StateDiscarded, StateSuperseded:
		switch {
		case age <= retryFirst:
			return "", 0
		case last.Input != "" && last.Input != input:
			return "changed", 0
		case last.State != StateApplied && !last.givenUp() && age > retryWait(last.Tries):
			return "failed", last.Tries + 1
		}
	}
	return "", 0 // among them an old split the owner decided
}

// retryWait is the wait after a run that failed for the tries-th time in a row.
func retryWait(tries int) time.Duration {
	wait := retryFirst
	for ; tries > 0 && wait < retryMax; tries-- {
		wait *= 2
	}
	return min(wait, retryMax)
}
