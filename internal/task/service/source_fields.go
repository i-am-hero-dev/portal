// Package service — source_fields.go applies the structured source of a task
// (where it came from) on create and update. Validation lives in
// model.NormalizeSource; this file maps "nil = unchanged, ClearSource = clear".
package service

import (
	"context"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// applySource sets or clears t.Source from an update and queues the activity
// entry in t.PendingLinkLog (applyLinks resets that slice before calling).
func applySource(ctx context.Context, t *model.Task, in *task.UpdateInput) error {
	if in.ClearSource && in.Source != nil {
		return errx.Validation("pass either source or clear_source, not both")
	}
	if !in.ClearSource && in.Source == nil {
		return nil
	}
	next, err := model.NormalizeSource(in.Source) // nil when clearing
	if err != nil {
		return err
	}
	if next != nil {
		next.ByPerson = person(ctx)
		if t.Source != nil && t.Source.URL == next.URL {
			next.ByPerson = t.Source.ByPerson // an edit of the title keeps whose file it is
		}
	}
	t.PendingLinkLog = append(t.PendingLinkLog, signLinks(ctx, model.DiffSource(t.Source, next, actorName(ctx), utc.Now()))...)
	t.Source = next
	return nil
}

// applyCreateSource sets the source of a new task and logs it as set.
func applyCreateSource(ctx context.Context, t *model.Task, in *task.CreateInput) error {
	src, err := model.NormalizeSource(in.Source)
	if err != nil {
		return err
	}
	if src != nil {
		src.ByPerson = person(ctx)
	}
	t.Source = src
	t.LinkHistory = append(t.LinkHistory, signLinks(ctx, model.DiffSource(nil, src, actorName(ctx), utc.Now()))...)
	return nil
}
