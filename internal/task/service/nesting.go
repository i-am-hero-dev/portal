// Package service — nesting.go holds the helpers for multi-level subtasks
// (action groups): depth checks on create, collecting descendants for a
// cascading delete, and walking auto-revert up the ancestor chain.
//
// Depth is not stored on the task; it is derived by walking ParentTaskID
// up. With at most task.MaxTaskDepth levels that is a few lookups, and
// there is no stored field to backfill or keep in sync.
package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	auditmodel "iamhero.dev/internal/audit/model"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/answerby"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// taskDepth returns the level of t: 1 for a root task, 2 for its child...
// The walk stops at MaxTaskDepth+1 so corrupt data (a parent cycle) cannot
// loop forever; such a task simply counts as too deep.
func (s *TaskService) taskDepth(ctx context.Context, t *model.Task) (int, error) {
	depth := 1
	for cur := t; cur.ParentTaskID != nil && depth <= task.MaxTaskDepth; depth++ {
		parent, err := s.storage.FindByID(ctx, *cur.ParentTaskID)
		if err != nil {
			return 0, fmt.Errorf("find ancestor: %w", err)
		}
		cur = parent
	}
	return depth, nil
}

// descendants returns every task below id, level by level. Lookup errors
// are logged and that branch skipped, so a delete still removes the rest.
func (s *TaskService) descendants(ctx context.Context, id bson.ObjectID) []*model.Task {
	var out []*model.Task
	level := []bson.ObjectID{id}
	for depth := 0; len(level) > 0 && depth < task.MaxTaskDepth; depth++ {
		var next []bson.ObjectID
		for _, pid := range level {
			children, err := s.storage.FindByParentID(ctx, pid)
			if err != nil {
				logctx.L(ctx, s.log).Warn("find subtasks for cascade delete", zap.Error(err), zap.String("parentID", pid.Hex()))
				continue
			}
			for _, c := range children {
				out = append(out, c)
				next = append(next, c.ID)
			}
		}
		level = next
	}
	return out
}

// persist runs a step that must follow a write that is already stored: a failed
// try is repeated, and the end of the request does not stop it.
func persist(ctx context.Context, step func(ctx context.Context) error) error {
	ctx = answerby.PastRequest(ctx)
	var err error
	for try := range 3 {
		time.Sleep(time.Duration(try) * 50 * time.Millisecond)
		if err = step(ctx); err == nil || errors.Is(err, task.ErrTaskNotFound) {
			return err
		}
	}
	return err
}

// reopenParent is checkParentAutoRevert after a subtask was stored as open.
func (s *TaskService) reopenParent(ctx context.Context, parentID bson.ObjectID) error {
	return persist(ctx, func(ctx context.Context) error { return s.checkParentAutoRevert(ctx, parentID) })
}

// confirmClosed reopens a just closed parent, while it is done by this very close, when a subtask
// that opened after the count found it not done yet, and also when nobody can tell.
func (s *TaskService) confirmClosed(ctx context.Context, closed *model.Task) (bool, error) {
	parentID := closed.ID
	var open int64
	countErr := persistAnew(ctx, func(ctx context.Context) (err error) {
		open, err = s.storage.CountByParentAndStatus(ctx, parentID, model.StatusDone)
		return err
	})
	if countErr == nil && open == 0 {
		return true, nil
	}
	// Of the closed task only: the ancestors have closes of their own and open as before.
	later := func(p *model.Task) bool { return p.ID == closed.ID && !sameClose(p, closed) }
	if err := persistAnew(ctx, func(ctx context.Context) error { return s.revertParentUnless(ctx, parentID, later) }); err != nil {
		return false, errors.Join(countErr, err)
	}
	if countErr != nil {
		return false, fmt.Errorf("parent reopened, its subtasks could not be counted: %w", countErr)
	}
	// The subtask may be closed again by now, and it found the parent done.
	ctx, cancel := recovering(ctx)
	defer cancel()
	return false, s.checkParentAutoComplete(ctx, parentID)
}

// checkParentAutoRevert reverts parent from "done" to "in_progress" when a subtask is reopened.
// Validates the transition against the project workflow; if the transition
// is not allowed, logs a warning but still proceeds (system override).
func (s *TaskService) checkParentAutoRevert(ctx context.Context, parentID bson.ObjectID) error {
	return s.revertParentUnless(ctx, parentID, func(*model.Task) bool { return false })
}

// revertParentUnless is checkParentAutoRevert that leaves a done parent which keep holds.
func (s *TaskService) revertParentUnless(ctx context.Context, parentID bson.ObjectID, keep func(*model.Task) bool) error {
	kept := false
	parent, reopened, err := task.EditStored(ctx, s.storage, parentID, func(parent *model.Task) (bool, error) {
		kept = parent.Status == model.StatusDone && keep(parent) // on each try: of the newest read
		if parent.Status != model.StatusDone || kept {
			return false, nil
		}
		s.warnIfInvalidTransition(ctx, parent, model.StatusInProgress, model.ReasonAutoRevert)
		systemMove(parent, model.StatusInProgress, model.ReasonAutoRevert)
		return true, nil
	})
	if err != nil {
		return fmt.Errorf("auto-revert parent: %w", err)
	}
	if kept {
		return nil
	}
	if !reopened {
		// Not done itself, but a done ancestor (closed by checkoff while
		// this branch was open) must still reopen.
		return s.revertGrandparent(answerby.PastRequest(ctx), parent, keep)
	}

	s.afterStore(ctx, func(ctx context.Context) { s.tellReverted(ctx, parent) })
	if parent.HeldBy != nil { // on hold again, if what it waits for still stands
		s.afterStore(ctx, func(ctx context.Context) { s.settled(ctx, parent) })
	}
	return s.revertGrandparent(answerby.PastRequest(ctx), parent, keep)
}

// tellReverted is what follows the stored reopening of a parent.
func (s *TaskService) tellReverted(ctx context.Context, parent *model.Task) {
	s.auditSvc.Insert(ctx, &auditmodel.Audit{
		From: model.StatusDone, To: model.StatusInProgress,
		ObjectResource: "task", ObjectAction: auditmodel.ActionUpdate,
		UserID: "system", ObjectID: parent.ID.Hex(),
	})

	tenantID := tenant.MustGet(ctx)
	s.publishEvent(ctx, "task.updated", tenantID, parent, "subtasks")
}

// reopenIfClosedMeanwhile reopens a parent that was open when the making of a
// subtask began and is done now. One that was done before stays so.
func (s *TaskService) reopenIfClosedMeanwhile(ctx context.Context, parent *model.Task) {
	if parent == nil || model.IsClosed(parent.Status) {
		return
	}
	err := persist(ctx, func(ctx context.Context) error {
		now, err := s.storage.FindByID(ctx, parent.ID)
		if err != nil || now.Status != model.StatusDone {
			return err
		}
		return s.checkParentAutoRevert(ctx, parent.ID)
	})
	if err != nil {
		logctx.L(ctx, s.log).Warn("reopen parent of a new subtask", zap.Error(err), zap.String("key", parent.Key))
	}
}

// revertGrandparent continues auto-revert one level up, so reopening a
// deep subtask reopens every done ancestor.
func (s *TaskService) revertGrandparent(ctx context.Context, parent *model.Task, keep func(*model.Task) bool) error {
	if parent.ParentTaskID == nil {
		return nil
	}
	return s.revertParentUnless(ctx, *parent.ParentTaskID, keep)
}

// settleParentAfterStatus completes or reopens the parent after a subtask's
// status changed (Update calls it once the task is stored).
func (s *TaskService) settleParentAfterStatus(ctx context.Context, t *model.Task, input *task.UpdateInput, oldStatus string) {
	if t.ParentTaskID == nil || input.Status == nil || t.Status == oldStatus {
		return
	}
	// A cancelled subtask no longer holds the parent open either, and a
	// parked (someday) one does not hold it open.
	if model.IsClosed(t.Status) || model.IsParked(t.Status) {
		if input.LeaveParent {
			return
		}
		if err := s.checkParentAutoComplete(ctx, *t.ParentTaskID); err != nil {
			logctx.L(ctx, s.log).Warn("auto-complete check failed", zap.Error(err))
		}
	} else if model.IsClosed(oldStatus) || model.IsParked(oldStatus) {
		if err := s.reopenParent(ctx, *t.ParentTaskID); err != nil {
			logctx.L(ctx, s.log).Warn("auto-revert check failed", zap.Error(err))
		}
	}
}
