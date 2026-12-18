package service

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

// Update validates and applies changes to an existing task. When a subtask's status
// changes to/from "done", triggers auto-complete or auto-revert of the parent task.
func (s *TaskService) Update(ctx context.Context, id string, input *task.UpdateInput) (*model.Task, error) {
	if input.CloseDirect {
		return s.closeDirect(ctx, id, input)
	}
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return nil, task.ErrTaskNotFound
	}

	t, err := s.storage.FindByID(ctx, oid)
	if err != nil {
		return nil, fmt.Errorf("find task for update: %w", err)
	}

	if err = s.refuseWhileAwaitingReview(ctx, t, input); err != nil {
		return nil, err
	}

	oldStatus := t.Status
	oldDescription := t.Description
	oldAssignee := assigneeOf(t)

	if err := s.applyUpdateFields(ctx, t, input); err != nil {
		return nil, err
	}
	if err := applyGTDFields(t, input); err != nil {
		return nil, err
	}
	if err := applyRepeat(t, input); err != nil {
		return nil, err
	}

	// BlockedBy validation — only for subtasks.
	// nil = don't change, empty slice = clear, non-empty = set new blockers.
	if input.BlockedBy != nil {
		if len(input.BlockedBy) == 0 {
			t.BlockedBy = nil
		} else {
			blockedByOIDs, bErr := s.parseAndValidateBlockedBy(ctx, t, input.BlockedBy)
			if bErr != nil {
				return nil, bErr
			}
			t.BlockedBy = blockedByOIDs
		}
	}

	if err := s.applyDependsOn(ctx, t, input, oldStatus); err != nil {
		return nil, err
	}
	move, mErr := s.applyParent(ctx, t, input)
	if mErr != nil {
		return nil, mErr
	}
	syncCompletedAt(t, oldStatus)

	tenantID := tenant.MustGet(ctx)

	// Record the status change in the embedded history now; the audit entry
	// waits until the task is stored.
	statusChanged := input.Status != nil && t.Status != oldStatus
	if statusChanged {
		note := ""
		if input.Reason != nil {
			note = *input.Reason
		}
		s.recordStatusChange(ctx, t, oldStatus, tenantID, note, input.Auto)
	}

	if err := s.markReview(ctx, t, oldStatus); err != nil {
		return nil, err
	}
	if err := s.storage.Update(ctx, t); err != nil {
		return nil, fmt.Errorf("update task: %w", err)
	}
	s.auditStatusChange(ctx, t, oldStatus, tenantID, statusChanged)
	s.recordDescriptionChange(ctx, t, oldDescription)
	s.finishParentMove(ctx, t, move)
	s.spawnNextOccurrence(ctx, t, oldStatus)
	if t.Status == model.StatusDone && oldStatus != model.StatusDone {
		s.publishEvent(ctx, "task.completed", tenant.MustGet(ctx), t)
	}
	s.healMootQuestions(ctx, t) // on the move to closed, and again on later updates if that write was lost

	s.clearStaleOnChange(ctx, t, statusChanged)

	s.publishEvent(ctx, "task.updated", tenantID, t)
	if statusChanged {
		notify(ctx, s.watcher, task.Change{TaskID: t.ID, Kind: task.ChangeStatus, From: oldStatus, To: t.Status, Task: t})
	}
	s.announceAssignee(ctx, t, oldAssignee)
	// A direct close passes through review without handing over: no prod check run.
	if !input.Auto {
		s.startProdChecksOnReview(ctx, t, oldStatus)
	}
	s.notifyReview(ctx, t, oldStatus)

	s.settleParentAfterStatus(ctx, t, input, oldStatus)

	s.log.Info("task updated", zap.String("key", t.Key), zap.String("tenantID", tenantID))
	return t, nil
}
