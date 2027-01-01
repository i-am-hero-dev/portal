package handout

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/orchestrator"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/readfirst"
	"iamhero.dev/internal/taskread"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/utc"
)

// fresh reads a task of work in full right before it is handed out: the look read only a
// few fields, and since then somebody may have taken it. The status stays as it was read,
// so that the assignment is refused when it changed.
func (h *Hands) fresh(ctx context.Context, u *orchestrator.UnheldBack) error {
	t, err := h.Tasks.GetByID(ctx, u.Task.ID.Hex())
	if refused(err) {
		return orchestrator.ErrTakenMeanwhile.Wrap(err)
	}
	if err != nil {
		return fmt.Errorf("read the task before it is handed out: %w", err)
	}
	if at := utc.Now(); t.Claim.ActiveAt(at) || t.Assignment.ActiveAt(at) || t.Status != u.Task.Status {
		return orchestrator.ErrTakenMeanwhile
	}
	u.Task = t
	return nil
}

func (h *Hands) text(ctx context.Context, u *orchestrator.UnheldBack, sessionID string) (string, error) {
	if u.Settle != nil {
		return u.Task.Key + " waits for its text, and you are free.\n\n" + taskread.SettleText(u.Task, *u.Settle), nil
	}
	if u.Work {
		read, err := readfirst.Builder{Tasks: h.Tasks, Comments: h.Comments}.For(ctx, u.Task)
		if err != nil {
			return "", err
		}
		return u.Task.Key + " is yours: it can be started and nobody has it. Claim it, do it and hand it over.\n\n" + read, nil
	}
	author := u.Author != nil && u.Author.SessionID == sessionID && !u.Author.Declined
	read, err := readfirst.Builder{Tasks: h.Tasks, Comments: h.Comments, ToAuthor: author, Conflict: u.Conflict}.For(ctx, u.Task)
	if err != nil {
		return "", err
	}
	text := u.Task.Key + " is yours: a review sent it back. Claim it, fix the points of its newest review and hand it over again."
	if author {
		text = u.Task.Key + " is yours: a review sent your commit back. When you have other work, it is your next task. Claim it, fix the points of its newest review and hand it over again."
	}
	if u.Conflict {
		text = u.Task.Key + " is yours: its pull request conflicts with its base branch. Claim it, merge that branch into yours, resolve and hand it over again."
	}
	return text + "\n\n" + read, nil
}

// stillAssigned is asked last before the message: the checks before it take a while, and the
// assignment may have been withdrawn, or replaced by one of another session, meanwhile.
func (h *Hands) stillAssigned(ctx context.Context, taskID bson.ObjectID, a *taskmodel.Assignment) error {
	now, err := h.Tasks.GetByID(ctx, taskID.Hex())
	switch {
	case refused(err):
		return orchestrator.ErrTakenMeanwhile.Wrap(err)
	case err != nil:
		return fmt.Errorf("read the assignment before its message: %w", err)
	case !now.Assignment.ActiveAt(utc.Now()) || now.Assignment.ID != a.ID:
		return orchestrator.ErrTakenMeanwhile
	}
	return nil
}

// lookAgain bounds the look after the message, which is taken also when the time of the run is over.
const lookAgain = 10 * time.Second

// sent looks at the assignment once more when its message is stored, which takes a while too.
// When it ended meanwhile the message is taken back, unless the session has it already:
// then it was sent, and the session may have claimed the task.
func (h *Hands) sent(ctx context.Context, u *orchestrator.UnheldBack, a *taskmodel.Assignment, id bson.ObjectID, pass taskread.Pass) error {
	ctx, done := context.WithTimeout(context.WithoutCancel(ctx), lookAgain)
	defer done()
	void := h.stillAssigned(ctx, u.Task.ID, a)
	if errors.Is(void, orchestrator.ErrTakenMeanwhile) {
		recalled, err := h.Messages.Recall(ctx, id)
		if err != nil {
			return fmt.Errorf("take the message of an ended assignment back: %w", err)
		}
		if recalled {
			// Taken back on purpose: not a message that got lost.
			if err := h.Assignments.MarkRecalled(ctx, u.Task.ID, a.ID); err != nil {
				return fmt.Errorf("mark the assignment as recalled: %w", err)
			}
			return void
		}
	} else if void != nil { // changes nothing about the message
		logctx.L(ctx, h.Logger).Warn("orchestrator: assignment not read after its message", zap.String("task", u.Task.Key), zap.Error(void))
	}
	return h.first(ctx, u.Task, a.Settle, pass)
}

// after asks o.After with the task as stored now. When it says no, the assignment is
// taken back unless the session already acted on it, and nothing is sent.
func (h *Hands) after(ctx context.Context, o *orchestrator.HandOut, a *taskmodel.Assignment) error {
	now, err := h.Tasks.GetByID(ctx, o.Task.ID.Hex())
	if err != nil {
		return fmt.Errorf("read the task after its assignment: %w", err)
	}
	if at := utc.Now(); now.Assignment == nil || now.Assignment.ID != a.ID || now.Claim.ActiveAt(at) {
		return orchestrator.ErrTakenMeanwhile // somebody else has it now: nothing to take back
	}
	stop := o.After(ctx, now)
	if stop == nil {
		_, stop = h.sameStep(ctx, o.Work, now)
	}
	if stop == nil || errors.Is(stop, orchestrator.ErrHeld) {
		return stop
	}
	return h.takeBack(ctx, o.Task.ID, a, stop)
}

// takeBack ends the assignment because of stop, once its message can reach nobody: another
// look may have sent it meanwhile. One that a session or a runner has keeps the assignment.
func (h *Hands) takeBack(ctx context.Context, taskID bson.ObjectID, a *taskmodel.Assignment, stop error) error {
	id, err := bson.ObjectIDFromHex(a.MessageID)
	if err != nil {
		return fmt.Errorf("the message id of the assignment: %w", err)
	}
	// Not wrapped: stop is a normal outcome, a failed take-back is not.
	free, err := h.Messages.GiveUp(ctx, id, a.SessionID)
	if err != nil {
		return fmt.Errorf("take the message back after %v: %w", stop, err)
	}
	if !free {
		return stop
	}
	if err := h.Assignments.CancelAssignment(ctx, taskID.Hex(), a); err != nil {
		return fmt.Errorf("take the assignment back after %v: %w", stop, err)
	}
	return stop
}

func asIamhero(ctx context.Context) context.Context {
	return actor.Set(ctx, actor.Actor{ID: orchestrator.HandOutActor, Type: actor.TypeSystem, Name: by})
}
