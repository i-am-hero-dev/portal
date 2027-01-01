package service

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	auditmodel "iamhero.dev/internal/audit/model"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// ReasonQABlocks is the reason in the history of a close that the second look took back.
const ReasonQABlocks = "epic QA: a finding blocks this close"

// checkEpicGate refuses a close while QA findings block the task, unless a person was shown
// each of them. It returns those the close goes over. A failed read refuses too.
func (s *TaskService) checkEpicGate(ctx context.Context, t *model.Task, shown []model.QABlocker) ([]model.QABlocker, error) {
	if s.epicGate == nil {
		return nil, nil
	}
	blockers, err := s.epicGate.Blockers(ctx, t)
	if err != nil {
		return nil, fmt.Errorf("check the QA findings before closing: %w", err)
	}
	if !model.AllShown(blockers, shown) {
		return nil, &task.QAFindingsError{Blockers: blockers}
	}
	return blockers, nil
}

// shownTo are the findings this update may close over: agents and the system confirm nothing.
func shownTo(ctx context.Context, input *task.UpdateInput) []model.QABlocker {
	if actor.FromContext(ctx, tenant.Get(ctx)).Type != actor.TypeUser {
		return nil
	}
	return input.QAConfirm
}

// parentBlocked is checkEpicGate for auto-complete, which has nobody to answer: it says on
// the task why it stays open.
func (s *TaskService) parentBlocked(ctx context.Context, parent *model.Task) bool {
	_, err := s.checkEpicGate(ctx, parent, nil)
	if err == nil {
		return false
	}
	s.explainBlocked(ctx, parent, err)
	return true
}

func (s *TaskService) explainBlocked(ctx context.Context, t *model.Task, why error) {
	logctx.L(ctx, s.log).Info("epic stays open", zap.String("key", t.Key), zap.Error(why))
	if s.notes == nil {
		return
	}
	// A failed read is said too, without its internals.
	body := "This task was not closed: whether an epic QA finding blocks it could not be read."
	var found *task.QAFindingsError
	if errors.As(why, &found) {
		body = "This task was not closed: " + found.Error() + "."
	}
	if _, err := s.notes.CreateTyped(ctx, t.ID.Hex(), body, model.CommentSystem); err != nil {
		logctx.L(ctx, s.log).Warn("could not explain why the epic stays open", zap.String("key", t.Key), zap.Error(err))
	}
}

// noteOpenFindings names the findings on a parent that open or parked subtasks keep open:
// auto-complete stops at those before it asks the gate.
func (s *TaskService) noteOpenFindings(ctx context.Context, parentID bson.ObjectID) {
	if s.epicGate == nil {
		return
	}
	parent, err := s.storage.FindByID(ctx, parentID)
	if err != nil {
		logctx.L(ctx, s.log).Warn("findings of the parent not read", zap.Error(err))
		return
	}
	if model.IsClosed(parent.Status) || model.IsParked(parent.Status) {
		return
	}
	// Nobody tried to close it, so only findings are said, and each set of them once.
	_, err = s.checkEpicGate(ctx, parent, nil)
	var found *task.QAFindingsError
	if !errors.As(err, &found) {
		if err != nil {
			logctx.L(ctx, s.log).Warn("findings of the parent not read", zap.Error(err))
		}
		return
	}
	notes, ok := s.notes.(notesOnce)
	if !ok {
		return
	}
	body := "Not closed yet: " + found.Error() + "."
	sum := sha256.Sum256([]byte(parent.ID.Hex() + body))
	_, err = notes.CreateWithID(ctx, bson.ObjectID(sum[:12]), parent.ID.Hex(), body, model.CommentSystem)
	if err != nil && !errors.Is(err, task.ErrCommentExists) {
		logctx.L(ctx, s.log).Warn("could not say which findings keep the epic open", zap.Error(err))
	}
}

// notesOnce writes a comment of a chosen id, so that it is not written twice.
type notesOnce interface {
	CreateWithID(ctx context.Context, id bson.ObjectID, taskID, body, commentType string) (*model.Comment, error)
}

// secondLook asks the gate again about a stored close, before it is announced. A block beyond
// shown, or a failed read, takes the close back: refused says why, now is the task stored then.
// record audits the refused close, so that it comes before what takes it back.
func (s *TaskService) secondLook(ctx context.Context, closed *model.Task, shown []model.QABlocker, record func()) (now *model.Task, refused, err error) {
	if _, refused = s.checkEpicGate(ctx, closed, shown); refused == nil {
		return closed, nil, nil
	}
	record()
	now, taken, err := s.takeBackClose(ctx, closed)
	ctx, cancel := recovering(ctx) // what settles the reopened task
	defer cancel()
	if err != nil {
		// No Conflict here: a rule's refusal would say that the task stays open, and it is done.
		logctx.L(ctx, s.log).Error("a blocked epic could not be reopened", zap.String("key", closed.Key), zap.Error(err))
		return closed, refused, fmt.Errorf("%s is stored done although %v: %v", closed.Key, refused, err)
	}
	if !taken && now.Status == model.StatusDone { // a later close
		return now, refused, nil
	}
	var found *task.QAFindingsError
	if !errors.As(refused, &found) { // a Conflict: auto-merge says it and does not go silent
		refused = errx.Conflict("the close was taken back: " + refused.Error())
	}
	if now.HeldBy != nil { // open again, by this or by a mark: on hold if the reason still stands
		now = s.settled(ctx, now)
	}
	if !taken {
		return now, refused, nil
	}
	return s.afterTakeBack(ctx, now), refused, nil
}

// retakeParentOf is reopenParentOf after the epic left done, with a limit for each try.
func (s *TaskService) retakeParentOf(ctx context.Context, t *model.Task) error {
	if t.ParentTaskID == nil {
		return nil
	}
	err := persistAnew(ctx, func(ctx context.Context) error { return s.checkParentAutoRevert(ctx, *t.ParentTaskID) })
	if err != nil && !errors.Is(err, task.ErrTaskNotFound) {
		return fmt.Errorf("reopen the parent of %s: %w", t.Key, err)
	}
	return nil
}

// sameClose reports that t is still done by the close that was stored as closed.
func sameClose(t, closed *model.Task) bool {
	return t.Status == model.StatusDone && len(t.StatusHistory) == len(closed.StatusHistory)
}

type takenBack struct{}

// afterTakeBack makes up for a defect's subtask that was closed again while the epic was
// still done: its auto-complete found nothing to do. Once, however the gate answers.
func (s *TaskService) afterTakeBack(ctx context.Context, epic *model.Task) *model.Task {
	if ctx.Value(takenBack{}) == epic.ID {
		return epic
	}
	if _, err := s.checkEpicGate(ctx, epic, nil); err != nil {
		return epic
	}
	err := s.checkParentAutoComplete(context.WithValue(ctx, takenBack{}, epic.ID), epic.ID)
	var now *model.Task
	readErr := persistAnew(ctx, func(ctx context.Context) (err error) {
		now, err = s.storage.FindByID(ctx, epic.ID)
		return err
	})
	if err = errors.Join(err, readErr); err != nil {
		logctx.L(ctx, s.log).Warn("auto-complete after a close was taken back", zap.String("key", epic.Key), zap.Error(err))
	}
	if readErr != nil {
		return unreadAfter(ctx, epic, readErr)
	}
	return now
}

// takeBackClose moves the task back only while it is done by this very close: a later
// close went through a reopen and added to the history. Any other edit does not protect it.
func (s *TaskService) takeBackClose(ctx context.Context, closed *model.Task) (now *model.Task, taken bool, err error) {
	err = persistAnew(ctx, func(ctx context.Context) (err error) {
		now, taken, err = task.EditStored(ctx, s.storage, closed.ID, func(t *model.Task) (bool, error) {
			if !sameClose(t, closed) {
				return false, nil
			}
			systemMove(t, model.StatusInProgress, ReasonQABlocks)
			return true, nil
		})
		return err
	})
	if err != nil {
		return nil, false, fmt.Errorf("take back the close of the epic: %w", err)
	}
	if !taken {
		return now, false, nil
	}
	ctx, cancel := recovering(ctx)
	defer cancel()
	s.auditSvc.Insert(ctx, &auditmodel.Audit{
		From: model.StatusDone, To: model.StatusInProgress,
		ObjectResource: "task", ObjectAction: auditmodel.ActionUpdate,
		UserID: "system", ObjectID: now.ID.Hex(),
	})
	s.publishEvent(ctx, "task.updated", tenant.MustGet(ctx), now, "head", "history", "activity", "dependency")
	// A sibling may have completed the parent over the task while it was done. On a limit of
	// its own: a publication that stalls does not use up its time.
	if err := s.retakeParentOf(ctx, now); err != nil {
		logctx.L(ctx, s.log).Warn("auto-revert check failed", zap.Error(err))
	}
	return now, true, nil
}
