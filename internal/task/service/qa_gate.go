package service

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/answerby"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// ReasonQAFindings is the reason in the history of an epic that a QA round moved back.
const ReasonQAFindings = "epic QA: the round has findings for this epic"

// QAJudge says whether the epic, as it was read, is to be marked for a round.
type QAJudge func(ctx context.Context, epic *model.Task) (bool, error)

// MarkQARound marks the round on the epic in one write on the revision that judge saw, and
// moves a done epic back to in_progress in the same write. An epic that moved on is judged
// again. A round that marked it before, or that a person closed the epic over, is not judged. A done parent is reopened before the epic's
// move: a stop in between leaves the move to a repeat, which undoes no later close of the parent.
func (s *TaskService) MarkQARound(ctx context.Context, epicID, round bson.ObjectID, judge QAJudge) (*model.Task, error) {
	var moved, parentReopened bool
	t, written, err := task.EditStored(ctx, s.storage, epicID, func(t *model.Task) (bool, error) {
		if !marksQA(t, round) {
			return false, nil
		}
		if yes, err := judge(ctx, t); err != nil || !yes {
			return false, err
		}
		moved = t.Status == model.StatusDone
		if moved {
			wasDone, err := s.parentDone(ctx, t)
			if err != nil {
				return false, err
			}
			if err := s.reopenParentOf(ctx, t); err != nil { // on each try that sees it done
				return false, err
			}
			parentReopened = parentReopened || wasDone
			s.warnIfInvalidTransition(ctx, t, model.StatusInProgress, ReasonQAFindings)
			systemMove(t, model.StatusInProgress, ReasonQAFindings)
		}
		t.PendingQAMark = &model.QAMark{Round: round}
		return true, nil
	})
	if err != nil {
		return nil, fmt.Errorf("mark a QA round on the epic: %w", err)
	}
	// The parent was reopened for a write that a newer epic then refused: it completes again.
	if !written && parentReopened {
		if err := s.completeAgain(ctx, t); err != nil {
			return nil, err
		}
	}
	if written {
		t.QAMarks, t.PendingQAMark = append(t.QAMarks, *t.PendingQAMark), nil
	}
	if !written || !moved {
		return t, nil
	}
	s.afterStore(ctx, func(ctx context.Context) { s.tellQAMarked(ctx, t) })
	// Again: a sibling that closed meanwhile may have completed the parent over the done epic.
	// On a limit of its own: a notice that stalls does not use up its time.
	s.afterStore(ctx, func(ctx context.Context) {
		if err := s.retakeParentOf(ctx, t); err != nil {
			logctx.L(ctx, s.log).Warn("auto-revert check failed", zap.Error(err))
		}
	})
	return t, nil
}

// completeAgain completes the parent again. A caller with a deadline does not wait for it.
func (s *TaskService) completeAgain(ctx context.Context, child *model.Task) error {
	again := func(ctx context.Context) error {
		if err := s.completeIfChildDone(ctx, child); err != nil {
			return fmt.Errorf("complete the parent of %s again: %w", child.Key, err)
		}
		return nil
	}
	if !answerby.Waits(ctx) {
		return again(answerby.PastRequest(ctx))
	}
	s.afterStore(ctx, func(ctx context.Context) {
		if err := again(ctx); err != nil {
			logctx.L(ctx, s.log).Warn("epic QA: a reopened parent stays open", zap.Error(err))
		}
	})
	return nil
}

// tellQAMarked is what follows the stored move of a done epic.
func (s *TaskService) tellQAMarked(ctx context.Context, t *model.Task) {
	tenantID := tenant.MustGet(ctx)
	s.auditStatusChange(ctx, t, model.StatusDone, "system", true) // the actor, as in the history
	s.publishEvent(ctx, "task.updated", tenantID, t, "head", "history", "activity", "dependency")
	notify(ctx, s.watcher, task.Change{TaskID: t.ID, Kind: task.ChangeStatus, From: model.StatusDone, To: t.Status, Task: t})
}

func marksQA(t *model.Task, round bson.ObjectID) bool {
	return t.QAMarkOf(round) == nil && !t.QAConfirmedOver(round)
}

// parentDone reports whether t has a parent that is done; a deleted one is not.
func (s *TaskService) parentDone(ctx context.Context, t *model.Task) (bool, error) {
	if t.ParentTaskID == nil {
		return false, nil
	}
	p, err := s.storage.FindByID(ctx, *t.ParentTaskID)
	if errors.Is(err, task.ErrTaskNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read the parent of %s: %w", t.Key, err)
	}
	return p.Status == model.StatusDone, nil
}

func (s *TaskService) reopenParentOf(ctx context.Context, t *model.Task) error {
	if t.ParentTaskID == nil {
		return nil
	}
	if err := s.reopenParent(ctx, *t.ParentTaskID); err != nil && !errors.Is(err, task.ErrTaskNotFound) {
		return fmt.Errorf("reopen the parent of %s: %w", t.Key, err)
	}
	return nil
}
