package reaction

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

// Blocked ends the reviews of a head whose pull request cannot be merged as it is.
type Blocked struct {
	Records interface {
		ByTask
		// Drop makes a record that still waits stale.
		Drop(ctx context.Context, id bson.ObjectID) error
	}
	// Stop ends the reviewers of the stale records, see Stopper.Stop.
	Stop  func(ctx context.Context, taskID bson.ObjectID) error
	Tasks interface {
		FindByID(ctx context.Context, id bson.ObjectID) (*taskmodel.Task, error)
	}
	Holds interface {
		EndReview(ctx context.Context, taskID, reviewID string) error
	}
	// Hosted stops the run of a review that was started by hand.
	Hosted interface {
		Stop(ctx context.Context, reviewID, runID bson.ObjectID, reason string) error
	}
}

const headBlocked = "its pull request conflicts with the base branch"

// EndReviews ends the reviews of the task that read sha in repo. A verdict that still comes
// is a record alone. A review of another commit stays. A repeat does what is left.
func (b *Blocked) EndReviews(ctx context.Context, taskID bson.ObjectID, repo, sha string) error {
	ctx = asReviewer(ctx, tenant.Get(ctx))
	all, err := b.Records.ByTask(ctx, taskID)
	if err != nil {
		return fmt.Errorf("load the reviews: %w", err)
	}
	for i := range all {
		r := &all[i]
		if r.Stale || r.State != StateRequested || r.ForRelease || !strings.EqualFold(r.Repo, repo) || !strings.EqualFold(r.SHA, sha) {
			continue
		}
		if err = b.Records.Drop(ctx, r.ID); err != nil {
			return fmt.Errorf("retire the review of %s: %w", r.ShortSHA(), err)
		}
	}
	if err = b.Stop(ctx, taskID); err != nil {
		return err
	}
	return b.endHold(ctx, taskID, sha)
}

// endHold ends the review in progress on the task itself. The run is stopped first: after
// the hold is gone a retry would not find it.
func (b *Blocked) endHold(ctx context.Context, taskID bson.ObjectID, sha string) error {
	t, err := b.Tasks.FindByID(ctx, taskID)
	if err != nil {
		return fmt.Errorf("load the task: %w", err)
	}
	h := t.ReviewHold
	if h == nil || !strings.EqualFold(h.SHA, sha) {
		return nil
	}
	if runID, hosted := runnermodel.CommitReviewerRun(h.SessionID); hosted {
		if err = b.Hosted.Stop(ctx, h.ID, runID, headBlocked); err != nil {
			return fmt.Errorf("stop the hosted review: %w", err)
		}
	}
	err = b.Holds.EndReview(ctx, taskID.Hex(), h.ID.Hex())
	if err != nil && !errors.Is(err, task.ErrReviewNotCurrent) {
		return fmt.Errorf("end the review of %s: %w", h.ShortSHA(), err)
	}
	return nil
}
