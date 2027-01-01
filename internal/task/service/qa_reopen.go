package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

// ReasonQAReopen is the reason in the history of a task that a QA round moved back.
const ReasonQAReopen = "epic QA: the finding is still open"

// qaReopenedAt is when the last QA round moved the task back.
func qaReopenedAt(t *model.Task) (time.Time, bool) {
	for _, c := range slices.Backward(t.StatusHistory) {
		if c.Reason == ReasonQAReopen && c.ActorType == "system" {
			return c.ChangedAt, true
		}
	}
	return time.Time{}, false
}

// closedSince reports whether the last close of the task was made at since or later, and not
// by the system, which may close over a child that it has not seen open.
func closedSince(t *model.Task, since time.Time) bool {
	for _, c := range slices.Backward(t.StatusHistory) {
		if c.To == model.StatusDone {
			return c.ActorType != "system" && !c.ChangedAt.Before(since)
		}
	}
	return false
}

// ReopenForQA moves the task from done to todo for the QA round, in one write that also
// marks the round on it. It moves only a task that is done, has moved moves times and has
// no mark of the round. It returns the task as it is then: the mark tells whether the
// round moved it, now or before. What follows is the caller's: ReopenDoneParent,
// AuditQAReopen, PublishQAReopen and NotifyQAReopen, which it can do after a stop.
func (s *TaskService) ReopenForQA(ctx context.Context, id, round bson.ObjectID, moves int) (*model.Task, error) {
	t, _, err := task.EditStored(ctx, s.storage, id, func(t *model.Task) (bool, error) {
		if t.Status != model.StatusDone || t.Round() != moves || t.QAReopenedBy(round) != nil {
			return false, nil
		}
		s.warnIfInvalidTransition(ctx, t, model.StatusTodo, ReasonQAReopen)
		systemMove(t, model.StatusTodo, ReasonQAReopen)
		t.QAReopens = append(t.QAReopens, model.QAReopen{Round: round, Moves: moves})
		return true, nil
	})
	if err != nil {
		return nil, fmt.Errorf("reopen a task for epic QA: %w", err)
	}
	return t, nil
}

// AuditQAReopen writes the audit row of the move from done to todo.
func (s *TaskService) AuditQAReopen(ctx context.Context, t *model.Task) {
	moved := *t
	moved.Status = model.StatusTodo
	s.auditStatusChange(ctx, &moved, model.StatusDone, tenant.MustGet(ctx), true)
}

// PublishQAReopen tells the live pages; the error lets the caller send it again.
func (s *TaskService) PublishQAReopen(ctx context.Context, t *model.Task) error {
	evt, err := eventmodel.NewEvent("task.updated", tenant.MustGet(ctx), "task-service", t)
	if err != nil {
		return fmt.Errorf("make the event of a QA reopen: %w", err)
	}
	evt.Meta.TaskPanels = []string{"head", "history", "activity", "dependency"}
	if err := s.publisher.Publish(ctx, evt); err != nil {
		return fmt.Errorf("publish a QA reopen: %w", err)
	}
	return nil
}

// NotifyQAReopen tells the watchers of the move from done to todo.
func (s *TaskService) NotifyQAReopen(ctx context.Context, t *model.Task) {
	notify(ctx, s.watcher, task.Change{TaskID: t.ID, Kind: task.ChangeStatus, From: model.StatusDone, To: model.StatusTodo, Task: t})
}

// ReopenDoneParent reopens the parent of a reopened child, and its ancestors, where they are
// done. It may be repeated: a parent that somebody closed after the child's reopen stays
// closed, and so does an epic that a person closed over the findings of the reopen's round.
// A parent that is deleted has nothing to reopen.
func (s *TaskService) ReopenDoneParent(ctx context.Context, child *model.Task) error {
	since, found := qaReopenedAt(child)
	// No persist: the caller's deadline holds, and it owes the revert until this succeeds.
	err := s.revertParentUnless(ctx, *child.ParentTaskID, func(p *model.Task) bool {
		return confirmedOver(p, child) || found && closedSince(p, since)
	})
	if err == nil {
		err = s.completeIfChildDone(ctx, child)
	}
	if errors.Is(err, task.ErrTaskNotFound) {
		return nil
	}
	return err
}

// confirmedOver reports whether a person closed the epic over the findings of the round
// that reopened the child last.
func confirmedOver(epic, child *model.Task) bool {
	n := len(child.QAReopens)
	return n > 0 && epic.QAConfirmedOver(child.QAReopens[n-1].Round)
}

// completeIfChildDone closes the parent again when the child was finished after the caller read
// it: that close may have found the parent still done, before the revert.
func (s *TaskService) completeIfChildDone(ctx context.Context, child *model.Task) error {
	now, err := s.storage.FindByID(ctx, child.ID)
	if err != nil || now.Status != model.StatusDone {
		return err
	}
	return s.checkParentAutoComplete(ctx, *child.ParentTaskID)
}
