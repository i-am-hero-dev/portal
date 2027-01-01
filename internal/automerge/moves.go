package automerge

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"go.uber.org/zap"

	"iamhero.dev/internal/delivery/model"
	taskdomain "iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

// move changes the task status and reports whether the task moved. One that cannot
// take it (the project's workflow forbids the step) stays where it is, as does one
// that somebody moved meanwhile, and the comment still tells the owner. Any other
// error is returned: nobody would move the task later.
func (a *Activity) move(ctx context.Context, t *taskmodel.Task, status string) (bool, error) {
	moved, err := a.Tasks.MoveStatus(ctx, t, status)
	return a.unlessRefused(ctx, t, status, moved, err)
}

func (a *Activity) unlessRefused(ctx context.Context, t *taskmodel.Task, status string, moved bool, err error) (bool, error) {
	if err != nil && !Refused(err) {
		return false, fmt.Errorf("move %s to %s: %w", t.Key, status, err)
	}
	if err != nil {
		logctx.L(ctx, a.Log).Warn("automerge: the task may not be moved", zap.String("task", t.Key), zap.String("to", status), zap.Error(err))
	}
	return moved, nil
}

// Refused: a rule says no to a change of a task. Any other error says nothing about
// the task, and neither does a save that others were always faster than.
func Refused(err error) bool {
	var e *errx.Error
	if errors.Is(err, taskdomain.ErrTaskChanged) || !errors.As(err, &e) {
		return false
	}
	switch e.Kind() {
	case errx.KindConflict, errx.KindForbidden, errx.KindValidation:
		return true
	default:
		return false
	}
}

// comesBack: the merge of in is the hand-over of a task in work. While another pull
// request of it is open that holds only when a failed check or a conflict took the
// task out of review, and none of the others has one: else somebody is at work on the
// rest, or a reviewer sent it back, and the last merge brings it to review.
func comesBack(t *taskmodel.Task, rec *model.Delivery, in Input) bool {
	if status, _ := t.WorkMove(); status != taskmodel.StatusInProgress {
		return false
	}
	others := 0
	for _, p := range rec.OpenPRs() {
		if p.Number == in.PR && strings.EqualFold(p.Repo, in.Repo) {
			continue // the event will say that it is merged
		}
		if rec.InRepair(p) {
			return false
		}
		others++
	}
	if others == 0 {
		return true
	}
	return takenOut(t)
}

// takenOut: the last move of the task is one of auto-merge out of review.
func takenOut(t *taskmodel.Task) bool {
	_, last := t.WorkMove()
	if last == nil {
		return false
	}
	return last.From == taskmodel.StatusReview && last.ChangedBy == model.AutoMergeActor && last.SentBackAt == ""
}

// handOverMerged moves a merged task to review in one write, also from the todo of a task
// nobody held. A hold that ended so between the read and the write decides nothing: once more.
func (a *Activity) handOverMerged(ctx context.Context, t *taskmodel.Task) error {
	moved, err := a.move(ctx, t, taskmodel.StatusReview)
	if err != nil || moved {
		return err
	}
	now, err := a.Tasks.Get(ctx, t.ID)
	if err != nil {
		return fmt.Errorf("load the task that did not move: %w", err)
	}
	_, last := now.WorkMove()
	if now.Round() != t.Round()+1 || now.WorkStatus() != taskmodel.StatusTodo || last == nil ||
		now.StatusHistory[t.Round()].Reason != taskmodel.NobodyHoldsIt {
		return nil
	}
	_, err = a.move(ctx, now, taskmodel.StatusReview)
	return err
}
