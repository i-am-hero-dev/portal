package handout

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/taskread"
	"iamhero.dev/pkg/utc"
)

// Gate says what of a task that nobody worked on may go to a session: the work, only the
// step to settle its text, or nothing before a reader read it. *taskread.Service has it.
type Gate interface {
	ForSession(ctx context.Context, t *taskmodel.Task, sessionID string) (taskread.Pass, error)
	HandedOut(ctx context.Context, t *taskmodel.Task, p taskread.Pass) error
}

// gate asks for u as it was just read, and notes the step on it.
func (h *Hands) gate(ctx context.Context, u *orchestrator.UnheldBack, sessionID string) (pass taskread.Pass, err error) {
	if h.Gate == nil {
		return pass, nil
	}
	pass, err = h.Gate.ForSession(ctx, u.Task, sessionID)
	switch {
	case errors.Is(err, taskread.ErrOwnReader):
		return pass, orchestrator.ErrNotThisSession.Wrap(err)
	case refused(err):
		return pass, orchestrator.ErrTakenMeanwhile.Wrap(err)
	case err != nil:
		return pass, fmt.Errorf("ask whether the text was read: %w", err)
	}
	u.SettleOnly(pass.Settle)
	return pass, nil
}

// MayStart implements orchestrator.HandOuts.
func (h *Hands) MayStart(ctx context.Context, t *taskmodel.Task) error {
	_, err := h.StartStep(ctx, t)
	return err
}

// StartStep is MayStart that also says when only the step to settle the text goes out.
func (h *Hands) StartStep(ctx context.Context, t *taskmodel.Task) (settle bool, err error) {
	if err = h.Held(ctx, t); err != nil || h.Gate == nil {
		return false, err
	}
	u := orchestrator.UnheldBack{Task: t}
	if err = h.fresh(ctx, &u); err != nil {
		return false, err
	}
	pass, err := h.gate(ctx, &u, "")
	return pass.Settle != nil, err
}

// Held implements orchestrator.HandOuts: it refuses a task that nobody has while the message
// of its last assignment can arrive.
func (h *Hands) Held(ctx context.Context, t *taskmodel.Task) error {
	now := utc.Now()
	if h.Hold == nil || t.Assignment.ActiveAt(now) || t.Claim.ActiveAt(now) {
		return nil
	}
	end := t.NewestEnd(now)
	if end == nil {
		return nil
	}
	until, err := h.Hold.Until(ctx, end)
	if err != nil || until.IsZero() {
		return err
	}
	return orchestrator.ErrTakenMeanwhile.Wrap(orchestrator.ErrPending.Wrap(task.PendingMessage(end, until)))
}

// first records the hand-out of work whose message is stored. Without the record a text that
// changes before the session claims the task is read once more, no worse.
func (h *Hands) first(ctx context.Context, t *taskmodel.Task, settle *bson.ObjectID, pass taskread.Pass) error {
	if h.Gate == nil || settle != nil || t.WorkedOnBefore() {
		return nil
	}
	if err := h.Gate.HandedOut(ctx, t, pass); err != nil {
		return fmt.Errorf("record the first hand-out: %w", err)
	}
	return nil
}

// sameStep asks again for a task that is assigned already: another answer about its text
// than the one its assignment was made for ends the assignment. For work only: a back is no
// first hand-out, and its author may have read the text once.
func (h *Hands) sameStep(ctx context.Context, work bool, t *taskmodel.Task) (taskread.Pass, error) {
	if !work {
		return taskread.Pass{}, nil
	}
	u := orchestrator.UnheldBack{Task: t}
	pass, err := h.gate(ctx, &u, t.Assignment.SessionID)
	was := t.Assignment.Settle
	switch {
	case errors.Is(err, orchestrator.ErrNotThisSession):
		return pass, orchestrator.ErrTakenMeanwhile.Wrap(err)
	case err != nil:
		return pass, err
	case h.Gate != nil && ((was == nil) != (pass.Settle == nil) || was != nil && *was != *pass.Settle):
		return pass, orchestrator.ErrTakenMeanwhile
	}
	return pass, nil
}
