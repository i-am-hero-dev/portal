package automerge

import (
	"context"
	"fmt"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// movedFor: the last move of the task is the one out of review for the verdict e. Another
// pull request of the task, or another verdict, may have made such a move as well.
func movedFor(t *taskmodel.Task, e *model.AutoMerge) bool {
	status, last := t.WorkMove()
	return status == taskmodel.StatusInProgress && takenOut(t) && last.MovedFor == sayKey(e)
}

// tellLeft tells the verdict for which a try before this one moved the task and then failed,
// when this look has found another one: a conflict in place of a red check, a hold. The same
// verdict is told by settle itself. It returns the record as it is now; wait: another look is at the
// pull request, and the verdict stays untold until the next one.
func (a *Activity) tellLeft(ctx context.Context, in Input, t *taskmodel.Task, rec *model.Delivery, d *Decision) (now *model.Delivery, wait bool, err error) {
	left := rec.CopyAutoMerge(in.Repo, in.PR, in.SHA)
	if left == nil || !left.LeftUntold(a.now()) {
		return rec, false, nil
	}
	if left.Reason == d.Reason && d.Action == ActionFail {
		return rec, false, nil
	}
	moved, err := a.Tasks.Get(ctx, t.ID)
	if err != nil {
		return nil, false, fmt.Errorf("load the task that was moved: %w", err)
	}
	if !movedFor(moved, left) {
		return rec, false, nil
	}
	entry := model.AutoMerge{Repo: in.Repo, Number: in.PR, SHA: in.SHA, Outcome: left.Outcome, Reason: left.Reason, Fix: left.Fix, Blocker: left.Blocker, At: a.now()}
	told, err := a.sayOnceBy(ctx, moved, &entry, a.sayer(&entry), func() (string, error) {
		conflict := Decision{Conflict: left.Outcome == model.AutoMergeConflict}
		return notMergedBody(&entry, true), a.endReviews(ctx, in, moved, &conflict, true)
	})
	if err != nil || !told {
		return rec, !told, err
	}
	now, err = a.record(ctx, t)
	return now, false, err
}

// dropLeft ends a look whose verdict does not stand. One that a try before it recorded and
// did not tell goes too: the task is in review, and nobody said that anything failed.
func (a *Activity) dropLeft(ctx context.Context, in Input, t *taskmodel.Task) (Result, error) {
	_, _, err := delivery.Change(ctx, a.Records, recordOf(t), func(rec *model.Delivery) bool {
		return rec.DropUntold(in.Repo, in.PR, in.SHA, a.now()) == nil
	})
	return Result{Action: ActionWait, Reason: overtakenWait}, err
}
