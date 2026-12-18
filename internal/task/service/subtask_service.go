package service

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	auditmodel "iamhero.dev/internal/audit/model"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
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
		shifted := false
		if oldOrder < newOrder && sib.DependencyOrder > oldOrder && sib.DependencyOrder <= newOrder {
			sib.DependencyOrder--
			shifted = true
		} else if oldOrder > newOrder && sib.DependencyOrder >= newOrder && sib.DependencyOrder < oldOrder {
			sib.DependencyOrder++
			shifted = true
		}
		if shifted {
			if uErr := s.storage.Update(ctx, sib); uErr != nil {
				return fmt.Errorf("shift sibling %s order: %w", sib.ID.Hex(), uErr)
			}
		}
	}

	t.DependencyOrder = newOrder
	t.UpdatedAt = utc.Now()
	return s.storage.Update(ctx, t)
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
	s.publishEvent(ctx, "task.deleted", tenantID, t)

	// Cascade delete to every descendant, at any depth.
	for _, sub := range s.descendants(ctx, oid) {
		if delErr := s.storage.SoftDelete(ctx, sub.ID); delErr != nil {
			s.log.Warn("cascade delete subtask", zap.Error(delErr), zap.String("subtaskID", sub.ID.Hex()))
			continue
		}
		s.publishEvent(ctx, "task.deleted", tenantID, sub)
	}

	s.log.Info("task deleted", zap.String("id", id), zap.String("tenantID", tenantID))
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
		return nil
	}
	// Cancelled steps are not finished work: a parent whose steps were all
	// cancelled is not done (and must not schedule a repeat).
	counts, err := s.storage.CountSubtasks(ctx, []bson.ObjectID{parentID})
	if err != nil {
		return fmt.Errorf("count done subtasks: %w", err)
	}
	if counts[parentID.Hex()].Done == 0 {
		return nil
	}

	parent, err := s.storage.FindByID(ctx, parentID)
	if err != nil {
		return fmt.Errorf("find parent for auto-complete: %w", err)
	}
	if model.IsClosed(parent.Status) { // a cancelled parent stays cancelled
		return nil
	}

	if s.parentWaitsForPerson(ctx, parent) || s.holdParentForQuestions(ctx, parent) {
		return nil
	}
	s.warnIfInvalidTransition(ctx, parent, model.StatusDone, "auto-complete")

	now := utc.Now()
	oldStatus := parent.Status
	parent.Status = model.StatusDone
	parent.UpdatedAt = now
	// Same bookkeeping as a manual status change: CompletedAt puts the parent
	// in "completed this week" and drives repeat-from-completion, and
	// LastStatusChangeAt feeds stale detection.
	syncCompletedAt(parent, oldStatus)
	parent.LastStatusChangeAt = &now
	parent.StatusHistory = append(parent.StatusHistory, model.StatusChange{
		From: oldStatus, To: model.StatusDone,
		ChangedBy: "system", ActorType: "system", ChangedAt: now, Reason: "auto-complete",
	})
	if err := s.storage.Update(ctx, parent); err != nil {
		return fmt.Errorf("auto-complete parent: %w", err)
	}
	s.closeMootQuestions(ctx, parent, "the task was closed")
	// A repeating parent finished by its subtasks schedules its next
	// occurrence, exactly like one ticked off by hand (HERO-41).
	s.spawnNextOccurrence(ctx, parent, oldStatus)

	s.auditSvc.Insert(ctx, &auditmodel.Audit{
		From: oldStatus, To: model.StatusDone,
		ObjectResource: "task", ObjectAction: auditmodel.ActionUpdate,
		UserID: "system", ObjectID: parent.ID.Hex(),
	})

	tenantID := tenant.MustGet(ctx)
	s.publishEvent(ctx, "task.updated", tenantID, parent)

	// The parent just became done; that may finish its own parent too.
	if parent.ParentTaskID != nil {
		return s.checkParentAutoComplete(ctx, *parent.ParentTaskID)
	}
	return nil
}

// checkParentAutoRevert reverts parent from "done" to "in_progress" when a subtask is reopened.
// Validates the transition against the project workflow; if the transition
// is not allowed, logs a warning but still proceeds (system override).
func (s *TaskService) checkParentAutoRevert(ctx context.Context, parentID bson.ObjectID) error {
	parent, err := s.storage.FindByID(ctx, parentID)
	if err != nil {
		return fmt.Errorf("find parent for auto-revert: %w", err)
	}
	if parent.Status != model.StatusDone {
		// Not done itself, but a done ancestor (closed by checkoff while
		// this branch was open) must still reopen.
		return s.revertGrandparent(ctx, parent)
	}

	s.warnIfInvalidTransition(ctx, parent, model.StatusInProgress, "auto-revert")

	now := utc.Now()
	parent.Status = model.StatusInProgress
	parent.UpdatedAt = now
	syncCompletedAt(parent, model.StatusDone) // leaving done clears CompletedAt
	parent.LastStatusChangeAt = &now
	parent.StatusHistory = append(parent.StatusHistory, model.StatusChange{
		From: model.StatusDone, To: model.StatusInProgress,
		ChangedBy: "system", ActorType: "system", ChangedAt: now, Reason: "auto-revert",
	})
	if err := s.storage.Update(ctx, parent); err != nil {
		return fmt.Errorf("auto-revert parent: %w", err)
	}

	s.auditSvc.Insert(ctx, &auditmodel.Audit{
		From: model.StatusDone, To: model.StatusInProgress,
		ObjectResource: "task", ObjectAction: auditmodel.ActionUpdate,
		UserID: "system", ObjectID: parent.ID.Hex(),
	})

	tenantID := tenant.MustGet(ctx)
	s.publishEvent(ctx, "task.updated", tenantID, parent)
	return s.revertGrandparent(ctx, parent)
}

// warnIfInvalidTransition checks the workflow and logs if the transition is disallowed.
// Auto-complete/revert are system overrides so this never blocks execution.
func (s *TaskService) warnIfInvalidTransition(ctx context.Context, t *model.Task, newStatus, reason string) {
	proj, err := s.projectStorage.FindByID(ctx, t.ProjectID)
	if err != nil {
		s.log.Warn("load project for workflow check", zap.Error(err), zap.String("reason", reason))
		return
	}
	wf := proj.Settings.StatusWorkflow
	if wf == nil {
		wf = model.DefaultWorkflow()
	}
	if !wf.IsValidTransition(t.Status, newStatus) {
		s.log.Warn("system override: workflow transition not allowed",
			zap.String("reason", reason),
			zap.String("from", t.Status),
			zap.String("to", newStatus),
			zap.String("taskID", t.ID.Hex()),
		)
	}
}
