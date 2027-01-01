// Package service — repeat_service.go applies repeat rules and creates the
// next occurrence when a repeating task is completed.
package service

import (
	"context"
	"fmt"

	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/logctx"
)

// applyRepeat sets or clears the repeat rule from an update.
func applyRepeat(t *model.Task, in *task.UpdateInput) error {
	if in.ClearRepeat {
		t.Repeat = nil
		return nil
	}
	if in.Repeat == nil {
		return nil
	}
	rule := *in.Repeat
	if err := rule.Validate(); err != nil {
		return err
	}
	if t.Repeat == nil {
		t.Repeat = &model.RepeatState{}
	}
	t.Repeat.Rule = rule
	return nil
}

// spawnNextOccurrence creates the next occurrence of a repeating task that
// just entered done. Idempotent via Repeat.NextID. Errors are logged, not
// returned: the completion itself already succeeded.
func (s *TaskService) spawnNextOccurrence(ctx context.Context, t *model.Task, oldStatus string) {
	if t.Repeat == nil || t.Repeat.NextID != nil || t.Status != model.StatusDone || oldStatus == model.StatusDone || t.CompletedAt == nil {
		return
	}
	next, err := s.createOccurrence(ctx, t)
	if err != nil {
		logctx.L(ctx, s.log).Error("create next occurrence failed", zap.String("key", t.Key), zap.Error(err))
		return
	}
	t.Repeat.NextID = &next.ID
	if _, _, err := task.EditStored(ctx, s.storage, t.ID, func(now *model.Task) (bool, error) {
		if now.Repeat == nil || now.Repeat.NextID != nil { // removed or linked meanwhile
			return false, nil
		}
		now.Repeat.NextID = &next.ID
		return true, nil
	}); err != nil {
		logctx.L(ctx, s.log).Error("link next occurrence failed", zap.String("key", t.Key), zap.Error(err))
	}
	logctx.L(ctx, s.log).Info("repeating task scheduled", zap.String("done", t.Key), zap.String("next", next.Key))
}

// createOccurrence copies t into a new open task with shifted dates.
func (s *TaskService) createOccurrence(ctx context.Context, t *model.Task) (*model.Task, error) {
	deferUntil, due := t.Repeat.Rule.NextDates(t, *t.CompletedAt)
	in := &task.CreateInput{
		ProjectID: t.ProjectID.Hex(), Title: t.Title, Description: t.Description,
		Type: t.Type, Priority: t.Priority, Flagged: t.Flagged, DatesCopied: true,
	}
	if t.ParentTaskID != nil {
		in.ParentTaskID = t.ParentTaskID.Hex()
	}
	if t.AssigneeID != nil {
		in.AssigneeID = *t.AssigneeID
	}
	if deferUntil != nil {
		in.DeferUntil = deferUntil.Format("2006-01-02T15:04:05Z07:00")
		in.DeferReason = t.DeferReason
	}
	if due != nil {
		in.DueAt = due.Format("2006-01-02T15:04:05Z07:00")
	}
	made, err := s.Create(ctx, in)
	if err != nil {
		return nil, fmt.Errorf("create occurrence: %w", err)
	}
	next, _, err := task.EditStored(ctx, s.storage, made.ID, func(next *model.Task) (bool, error) {
		if next.Repeat != nil { // somebody gave the new task a rule already
			return false, nil
		}
		next.Repeat = &model.RepeatState{Rule: t.Repeat.Rule}
		return true, nil
	})
	if err != nil {
		return nil, fmt.Errorf("copy repeat rule to occurrence: %w", err)
	}
	// The owner's yes to the template goes with it, so a scheduled run of
	// the next occurrence needs no new click (HERO-286). Its own write:
	// Update sets a fixed field list.
	if t.RunApproval != nil {
		if err := s.ApproveRun(ctx, next.ID.Hex(), t.RunApproval); err != nil {
			logctx.L(ctx, s.log).Error("copy run approval to occurrence", zap.String("key", t.Key), zap.Error(err))
		} else {
			next.RunApproval = t.RunApproval
		}
	}
	s.copyTags(ctx, t.Tags, next, "copy tag to occurrence")
	// A repeating checklist keeps its steps (HERO-48), dates moved with the
	// parent (HERO-60). A failed copy is
	// logged, not returned: the next occurrence itself already exists.
	if err := s.copySubtasks(ctx, t, next, occurrenceShift(t, next)); err != nil {
		logctx.L(ctx, s.log).Error("copy subtasks to occurrence", zap.String("key", t.Key), zap.Error(err))
	}
	return next, nil
}
