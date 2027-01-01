package reaction

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// HeadMoved treats a push to the pull request of a task in review like another
// hand-over that comes when nothing was pushed for Grace: the tier is read from the new
// diff at once, and then the new commit gets the reviews that the project or the tier asks for.
type HeadMoved struct {
	Hook  Hook
	Tasks interface {
		FindByID(ctx context.Context, id bson.ObjectID) (*taskmodel.Task, error)
		ApplyTier(ctx context.Context, taskID bson.ObjectID, ch *tasktier.Change, actual *tasktier.Actual) error
	}
	Records interface {
		Find(ctx context.Context, taskID bson.ObjectID) (*deliverymodel.Delivery, error)
	}
	// Replaced ends the reviews of the earlier commits, see Stopper.HeadsReplaced; nil: the
	// plan does it.
	Replaced func(ctx context.Context, taskID bson.ObjectID, repo string, prs []int) error
}

// HeadMoved implements delivery.HeadMoves. The reviews of the commits that the push
// replaced end first. While that fails nothing is started for the new commit, not even its
// wait: the error has the caller try again.
func (h *HeadMoved) HeadMoved(ctx context.Context, taskID bson.ObjectID, repo string, prs []int) error {
	t, err := h.Tasks.FindByID(ctx, taskID)
	if err != nil {
		return fmt.Errorf("load task: %w", err)
	}
	if taskmodel.IsClosed(t.Status) {
		return nil
	}
	if h.Replaced != nil {
		if err = h.Replaced(ctx, taskID, repo, prs); err != nil {
			return fmt.Errorf("end the reviews of the earlier commits: %w", err)
		}
	}
	return h.moved(ctx, t, repo, prs)
}

func (h *HeadMoved) moved(ctx context.Context, t *taskmodel.Task, repo string, prs []int) error {
	if t.WorkStatus() != taskmodel.StatusReview {
		// The hand-over that is still to come does it, or after a back, when none comes,
		// the look at pushed work.
		return h.wait(ctx, t, repo, prs)
	}
	// A tier that cannot be marked must not keep the commit from its review.
	merr := h.Hook.BeforeReview(ctx, t)
	if merr == nil && t.PendingTier != nil {
		if merr = h.Tasks.ApplyTier(ctx, t.ID, &t.PendingTier.Change, &t.PendingTier.Actual); merr != nil {
			merr = fmt.Errorf("mark the tier of the new commit as not read: %w", merr)
		}
	}
	if merr == nil {
		merr = h.Hook.Next.OnReview(ctx, t)
	}
	// The plan leaves a commit out that waits. It is asked all the same: from now on the tests
	// of the commit before count no more, and one that was handed over already is settled.
	return errors.Join(merr, h.Hook.HandedOver(ctx, t.ID), h.wait(ctx, t, repo, prs))
}

// wait starts the wait of each new commit, from the time of its push: to be told of the
// same commit again makes it no longer.
func (h *HeadMoved) wait(ctx context.Context, t *taskmodel.Task, repo string, prs []int) error {
	rec, err := h.Records.Find(ctx, t.ID)
	if errors.Is(err, delivery.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("load the delivery record: %w", err)
	}
	for _, n := range prs {
		pr := rec.FindPR(repo, n)
		if pr == nil {
			continue
		}
		if err = h.Hook.Start.Pushed(ctx, t.ID, delivery.PushedWorkOf{Repo: repo, PR: n, At: pr.HeadAt}); err != nil {
			return fmt.Errorf("have the new commit of PR #%d looked at: %w", n, err)
		}
	}
	return nil
}
