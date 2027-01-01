package service

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	auditmodel "iamhero.dev/internal/audit/model"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/answerby"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// ListSubtasks returns subtasks of a parent task sorted by dependency order.
func (s *TaskService) ListSubtasks(ctx context.Context, parentID string) ([]*model.Task, error) {
	oid, err := bson.ObjectIDFromHex(parentID)
	if err != nil {
		return nil, task.ErrTaskNotFound
	}
	return s.storage.FindByParentID(ctx, oid)
}

// ReorderSubtask moves a subtask to a new position, shifting siblings accordingly.
func (s *TaskService) ReorderSubtask(ctx context.Context, taskID string, newOrder int) error {
	oid, err := bson.ObjectIDFromHex(taskID)
	if err != nil {
		return task.ErrTaskNotFound
	}

	t, err := s.storage.FindByID(ctx, oid)
	if err != nil {
		return err
	}
	if t.ParentTaskID == nil {
		return errx.Validation("only subtasks can be reordered")
	}

	siblings, err := s.storage.FindByParentID(ctx, *t.ParentTaskID)
	if err != nil {
		return fmt.Errorf("find siblings: %w", err)
	}
	if newOrder < 0 || newOrder >= len(siblings) {
		return errx.Validation("order out of bounds")
	}

	oldOrder := t.DependencyOrder
	if oldOrder == newOrder {
		return nil
	}

	for _, sib := range siblings {
		if sib.ID == t.ID {
			continue
		}
		order := sib.DependencyOrder
		if oldOrder < newOrder && order > oldOrder && order <= newOrder {
			order--
		} else if oldOrder > newOrder && order >= newOrder && order < oldOrder {
			order++
		}
		if order != sib.DependencyOrder {
			if err := s.placeSubtask(ctx, sib.ID, *t.ParentTaskID, order); err != nil {
				return fmt.Errorf("shift sibling %s order: %w", sib.ID.Hex(), err)
			}
		}
	}
	return s.placeSubtask(ctx, t.ID, *t.ParentTaskID, newOrder)
}

// placeSubtask stores the position of a subtask, unless it left the parent.
func (s *TaskService) placeSubtask(ctx context.Context, id, parentID bson.ObjectID, order int) error {
	_, _, err := task.EditStored(ctx, s.storage, id, func(t *model.Task) (bool, error) {
		if t.ParentTaskID == nil || *t.ParentTaskID != parentID {
			return false, nil
		}
		t.DependencyOrder = order
		return true, nil
	})
	return err
}

// Delete soft-deletes a task. If the task is a parent, cascades deletion to all subtasks.
func (s *TaskService) Delete(ctx context.Context, id string) error {
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return task.ErrTaskNotFound
	}

	t, err := s.storage.FindByID(ctx, oid)
	if err != nil {
		return fmt.Errorf("find task for delete: %w", err)
	}

	if err := s.storage.SoftDelete(ctx, oid); err != nil {
		return fmt.Errorf("delete task: %w", err)
	}

	tenantID := tenant.MustGet(ctx)
	s.requestHostedStop(ctx, oid)
	s.syncWake(ctx, oid, t.WakeAt(), nil)
	s.notifyLinkFiles(ctx, oid, t.Links, nil)
	s.publishEvent(ctx, "task.deleted", tenantID, t)

	// Cascade delete to every descendant, at any depth.
	for _, sub := range s.descendants(ctx, oid) {
		if delErr := s.storage.SoftDelete(ctx, sub.ID); delErr != nil {
			logctx.L(ctx, s.log).Warn("cascade delete subtask", zap.Error(delErr), zap.String("subtaskID", sub.ID.Hex()))
			continue
		}
		s.requestHostedStop(ctx, sub.ID)
		s.syncWake(ctx, sub.ID, sub.WakeAt(), nil)
		s.notifyLinkFiles(ctx, sub.ID, sub.Links, nil)
		s.publishEvent(ctx, "task.deleted", tenantID, sub)
	}

	logctx.L(ctx, s.log).Info("task deleted", zap.String("id", id), zap.String("tenantID", tenantID))
	return nil
}

// checkParentAutoComplete sets parent to "done" when all subtasks are done.
// Validates the transition against the project workflow; if the transition
// is not allowed, logs a warning but still proceeds (system override).
func (s *TaskService) checkParentAutoComplete(ctx context.Context, parentID bson.ObjectID) error {
	notDone, err := s.storage.CountByParentAndStatus(ctx, parentID, model.StatusDone)
	if err != nil {
		return fmt.Errorf("count non-done subtasks: %w", err)
	}
	if notDone > 0 {
		s.noteOpenFindings(ctx, parentID)
		return nil
	}
	// Cancelled steps are not finished work: a parent whose steps were all
	// cancelled is not done (and must not schedule a repeat).
	counts, err := s.storage.CountSubtasks(ctx, []bson.ObjectID{parentID})
	if err != nil {
		return fmt.Errorf("count done subtasks: %w", err)
	}
	if counts[parentID.Hex()].Done == 0 {
		s.noteOpenFindings(ctx, parentID)
		return nil
	}

	var oldStatus string
	parent, completed, err := task.EditStored(ctx, s.storage, parentID, func(parent *model.Task) (bool, error) {
		// A cancelled parent stays cancelled, a parked one waits for the decision
		// to do it.
		if model.IsClosed(parent.Status) || model.IsParked(parent.Status) {
			return false, nil
		}
		// Findings first: they are the reason no person can override.
		if s.parentBlocked(ctx, parent) || s.parentWaitsForPerson(ctx, parent) || s.holdParentForQuestions(ctx, parent) {
			return false, nil
		}
		s.warnIfInvalidTransition(ctx, parent, model.StatusDone, model.ReasonAutoComplete)
		oldStatus = parent.WorkStatus()
		systemMove(parent, model.StatusDone, model.ReasonAutoComplete)
		return true, nil
	})
	if err != nil {
		return fmt.Errorf("auto-complete parent: %w", err)
	}
	if !completed {
		return nil
	}
	ctx = answerby.PastRequest(ctx) // stored: what follows does not stop with the request
	s.auditSvc.Insert(ctx, &auditmodel.Audit{
		From: oldStatus, To: model.StatusDone,
		ObjectResource: "task", ObjectAction: auditmodel.ActionUpdate,
		UserID: "system", ObjectID: parent.ID.Hex(),
	})

	if closed, err := s.confirmClosed(ctx, parent); err != nil || !closed {
		return err
	}
	ctx, cancel := recovering(ctx) // a recount that was tried again may have used the limit up
	defer cancel()
	if now, refused, err := s.secondLook(ctx, parent, nil, func() {}); refused != nil {
		if err == nil && now.Status != model.StatusDone {
			ctx, cancel := recovering(ctx)
			defer cancel()
			s.explainBlocked(ctx, parent, refused)
		}
		return err
	}
	noteOwnClose(ctx, parent)
	s.afterAutoComplete(ctx, parent, oldStatus)
	// The parent just became done; that may finish its own parent too.
	if parent.ParentTaskID != nil && s.standing(ctx, parent)() {
		return s.checkParentAutoComplete(ctx, *parent.ParentTaskID)
	}
	return nil
}

// systemMove changes the status with the same bookkeeping as a move by hand:
// CompletedAt puts the task in "completed this week" and drives
// repeat-from-completion, LastStatusChangeAt feeds stale detection.
func systemMove(t *model.Task, to, reason string) {
	t.EndHold()
	now, from := utc.Now(), t.Status
	t.Status = to
	syncCompletedAt(t, from)
	t.LastStatusChangeAt = &now
	t.StatusHistory = append(t.StatusHistory, model.StatusChange{
		From: from, To: to,
		ChangedBy: "system", ActorType: "system", ChangedAt: now, Reason: reason,
	})
}

// warnIfInvalidTransition checks the workflow and logs if the transition is disallowed.
// Auto-complete/revert are system overrides so this never blocks execution.
func (s *TaskService) warnIfInvalidTransition(ctx context.Context, t *model.Task, newStatus, reason string) {
	proj, err := s.projectStorage.FindByID(ctx, t.ProjectID)
	if err != nil {
		logctx.L(ctx, s.log).Warn("load project for workflow check", zap.Error(err), zap.String("reason", reason))
		return
	}
	wf := proj.Settings.StatusWorkflow
	if wf == nil {
		wf = model.DefaultWorkflow()
	}
	if !wf.IsValidTransition(t.WorkStatus(), newStatus) {
		logctx.L(ctx, s.log).Warn("system override: workflow transition not allowed",
			zap.String("reason", reason),
			zap.String("from", t.WorkStatus()),
			zap.String("to", newStatus),
			zap.String("taskID", t.ID.Hex()),
		)
	}
}
