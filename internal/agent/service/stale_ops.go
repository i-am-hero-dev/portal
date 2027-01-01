// Package service — stale_ops.go provides ClearStaleFlag, SnoozeTask, and
// GetStaleCount operations for the stale detection service. Extracted to keep
// individual files under the 255-line limit.
package service

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agent/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/utc"
)

// ClearStaleFlag clears the staleness flag on a single task.
func (s *StaleDetectionServiceImpl) ClearStaleFlag(ctx context.Context, taskID string) error {
	oid, err := bson.ObjectIDFromHex(taskID)
	if err != nil {
		return fmt.Errorf("invalid task ID: %w", err)
	}

	if err := s.taskStorage.ClearStale(ctx, oid); err != nil {
		return fmt.Errorf("clear stale flag: %w", err)
	}

	logctx.L(ctx, s.log).Info("cleared stale flag", zap.String("taskID", taskID))
	return nil
}

// SnoozeTask clears the stale flag and adds a synthetic StatusHistory entry
// to prevent re-detection until the threshold passes again. The synthetic
// entry resets lastStatusChangeAt to now.
func (s *StaleDetectionServiceImpl) SnoozeTask(ctx context.Context, taskID string) error {
	oid, err := bson.ObjectIDFromHex(taskID)
	if err != nil {
		return fmt.Errorf("invalid task ID: %w", err)
	}

	// Load task to get current status.
	t, err := s.taskStorage.FindByID(ctx, oid)
	if err != nil {
		return fmt.Errorf("find task for snooze: %w", err)
	}

	// Only a task the detector flagged can be snoozed: otherwise any
	// tasks:write token could append history entries to any task (HERO-328).
	if !t.IsStale() {
		return errx.Conflict("task is not stale: nothing to snooze")
	}

	// Clear stale flag.
	if clearErr := s.taskStorage.ClearStale(ctx, oid); clearErr != nil {
		return fmt.Errorf("clear stale during snooze: %w", clearErr)
	}

	// Add synthetic StatusHistory entry to reset lastStatusChangeAt.
	who := actor.FromContext(ctx, t.TenantID)
	if _, _, err := task.EditStored(ctx, s.taskStorage, oid, func(t *taskmodel.Task) (bool, error) {
		now := utc.Now()
		t.StatusHistory = append(t.StatusHistory, taskmodel.StatusChange{
			From:      t.WorkStatus(),
			To:        t.WorkStatus(),
			ChangedBy: "system",
			ChangedAt: now,
			Reason:    "snoozed",
			ActorType: string(who.Type), // the real caller, so cycle checks can tell an agent from a person
			ActorName: who.Name,
		})
		t.LastStatusChangeAt = &now
		return true, nil
	}); err != nil {
		return fmt.Errorf("update task after snooze: %w", err)
	}

	logctx.L(ctx, s.log).Info("snoozed stale task", zap.String("taskKey", t.Key))
	return nil
}

// GetStaleCount returns the number of stale tasks in a project.
// Used by dashboard badges ("N tasks need attention").
func (s *StaleDetectionServiceImpl) GetStaleCount(ctx context.Context, projectID string) (int, error) {
	oid, err := bson.ObjectIDFromHex(projectID)
	if err != nil {
		return 0, fmt.Errorf("invalid project ID: %w", err)
	}

	tasks, err := s.taskStorage.FindStaleByProject(ctx, oid)
	if err != nil {
		return 0, fmt.Errorf("find stale by project: %w", err)
	}

	return len(tasks), nil
}

// ListStaleTasks returns stale task info for a project, sorted by staleness
// descending. Used by the stale tasks list API endpoint.
func (s *StaleDetectionServiceImpl) ListStaleTasks(ctx context.Context, projectID string) ([]model.StaleTaskInfo, error) {
	oid, err := bson.ObjectIDFromHex(projectID)
	if err != nil {
		return nil, fmt.Errorf("invalid project ID: %w", err)
	}

	tasks, err := s.taskStorage.FindStaleByProject(ctx, oid)
	if err != nil {
		return nil, fmt.Errorf("list stale tasks: %w", err)
	}

	items := make([]model.StaleTaskInfo, 0, len(tasks))
	for _, t := range tasks {
		var staleAt time.Time
		if t.StaleAt != nil {
			staleAt = *t.StaleAt
		}
		items = append(items, model.StaleTaskInfo{
			TaskID:              t.ID,
			TaskKey:             t.Key,
			Title:               t.Title,
			Status:              t.Status,
			DaysSinceLastChange: t.DaysSinceLastChange,
			StaleAt:             staleAt,
		})
	}

	return items, nil
}
