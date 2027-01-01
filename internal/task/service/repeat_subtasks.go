// Package service — repeat_subtasks.go copies the steps of a repeating task
// into its next occurrence, so a repeating checklist keeps its items.
package service

import (
	"context"
	"fmt"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/logctx"
)

// copySubtasks recreates the subtasks of from under to, as new open tasks in
// the same order with title, description, type, priority and tags. Nested
// steps are copied too; depth stays bounded because the copy mirrors a tree
// that already respects MaxTaskDepth. A step's defer/due dates move by
// shift, the distance the parent's own date moved ("two days before the
// parent is due" stays so); with no shift the steps are undated. Claims,
// comments and repeat rules are not copied: only the parent repeats.
func (s *TaskService) copySubtasks(ctx context.Context, from, to *model.Task, shift *time.Duration) error {
	subs, err := s.storage.FindByParentID(ctx, from.ID)
	if err != nil {
		return fmt.Errorf("list subtasks of %s: %w", from.Key, err)
	}
	for _, sub := range subs {
		in := &task.CreateInput{
			ParentTaskID: to.ID.Hex(), Title: sub.Title, Description: sub.Description,
			Type: sub.Type, Priority: sub.Priority,
			DeferUntil: shiftedDate(sub.DeferUntil, shift), DueAt: shiftedDate(sub.DueAt, shift), DatesCopied: true,
		}
		if in.DeferUntil != "" {
			in.DeferReason = sub.DeferReason
		}
		cp, err := s.Create(ctx, in)
		if err != nil {
			return fmt.Errorf("copy subtask %s: %w", sub.Key, err)
		}
		s.copyTags(ctx, sub.Tags, cp, "copy tag to repeated subtask")
		if err := s.copySubtasks(ctx, sub, cp, shift); err != nil {
			return err
		}
	}
	return nil
}

// occurrenceShift is how far the parent's dates moved from t to next: by its
// due date when both have one, else by its defer date. Nil when the parent
// has no date to measure from, so its steps get no dates either.
func occurrenceShift(t, next *model.Task) *time.Duration {
	var d time.Duration
	switch {
	case t.DueAt != nil && next.DueAt != nil:
		d = next.DueAt.Sub(*t.DueAt)
	case t.DeferUntil != nil && next.DeferUntil != nil:
		d = next.DeferUntil.Sub(*t.DeferUntil)
	default:
		return nil
	}
	return &d
}

// shiftedDate moves a step date by shift, in the RFC3339 form CreateInput
// takes; "" (no date) when the step had none or there is no shift.
func shiftedDate(at *time.Time, shift *time.Duration) string {
	if at == nil || shift == nil {
		return ""
	}
	return at.Add(*shift).UTC().Format(time.RFC3339)
}

// copyTags puts tags on a new occurrence through the tag checker (HERO-179
// review: a repo: tag whose repo left the project must not come back with
// every repeat). A refused or failed tag is logged and skipped: the
// occurrence itself already exists. Each set goes to the tag history.
func (s *TaskService) copyTags(ctx context.Context, tags []model.TagPair, to *model.Task, what string) {
	for _, tag := range tags {
		if s.tagChecker != nil {
			if err := s.tagChecker.CheckTag(ctx, to, tag); err != nil {
				logctx.L(ctx, s.log).Info(what+": refused", zap.String("task", to.Key), zap.String("tag", tag.Key), zap.Error(err))
				continue
			}
		}
		if err := s.storage.SetTag(ctx, to.ID, tag, "repeat", ""); err != nil {
			logctx.L(ctx, s.log).Warn(what, zap.String("tag", tag.Key), zap.Error(err))
		}
	}
}
