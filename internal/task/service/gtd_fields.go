// Package service — gtd_fields.go applies the GTD scheduling fields
// (defer, due, flag) and keeps CompletedAt in sync with the done status.
package service

import (
	"context"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// ParseDate accepts "2006-01-02" (start of that day, UTC) or RFC3339.
// An empty string means "no date" and returns nil.
func ParseDate(raw string) (*time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil //nolint:nilnil // nil date is the valid "cleared" value
	}
	if t, err := time.Parse("2006-01-02", raw); err == nil {
		return &t, nil
	}
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return nil, errx.Validation("invalid date " + raw + ": use YYYY-MM-DD or RFC3339")
	}
	u := t.UTC()
	return &u, nil
}

// applyGTDFields applies defer/due/flag from an update.
func applyGTDFields(t *model.Task, in *task.UpdateInput) error {
	if in.DeferUntil != nil {
		d, err := ParseDate(*in.DeferUntil)
		if err != nil {
			return err
		}
		t.DeferUntil = d
	}
	if in.DueAt != nil {
		d, err := ParseDate(*in.DueAt)
		if err != nil {
			return err
		}
		t.DueAt = d
	}
	if in.Flagged != nil {
		t.Flagged = *in.Flagged
	}
	return nil
}

// applyCreateGTDFields sets defer/due/flag on a new task, and the id the
// caller preassigned (CreateInput.ID) so that a repeated creation collides
// with the first instead of making a second task.
func applyCreateGTDFields(t *model.Task, in *task.CreateInput) error {
	if in.ID != "" {
		id, err := bson.ObjectIDFromHex(in.ID)
		if err != nil {
			return task.ErrTaskNotFound
		}
		t.ID = id
	}
	deferUntil, err := ParseDate(in.DeferUntil)
	if err != nil {
		return err
	}
	due, err := ParseDate(in.DueAt)
	if err != nil {
		return err
	}
	t.DeferUntil, t.DueAt, t.Flagged = deferUntil, due, in.Flagged
	return nil
}

// syncCompletedAt stamps CompletedAt on entering done and clears it on leaving.
func syncCompletedAt(t *model.Task, oldStatus string) {
	switch {
	case t.Status == model.StatusDone && oldStatus != model.StatusDone:
		now := utc.Now()
		t.CompletedAt = &now
	case t.Status != model.StatusDone:
		t.CompletedAt = nil
	}
}

// SubtaskCounts returns done/total direct subtasks per parent. IDs that are
// not valid hex are skipped: they come from rows we built, so a bad one is
// a bug elsewhere and must not fail the whole list.
func (s *TaskService) SubtaskCounts(ctx context.Context, parentIDs []string) (map[string]model.SubtaskCount, error) {
	oids := make([]bson.ObjectID, 0, len(parentIDs))
	for _, id := range parentIDs {
		if oid, err := bson.ObjectIDFromHex(id); err == nil {
			oids = append(oids, oid)
		}
	}
	return s.storage.CountSubtasks(ctx, oids)
}

// ProjectStepCounts returns done/total top-level tasks per project, the
// "step 2 of 5" of a sequential project. Invalid IDs are skipped.
func (s *TaskService) ProjectStepCounts(ctx context.Context, projectIDs []string) (map[string]model.SubtaskCount, error) {
	oids := make([]bson.ObjectID, 0, len(projectIDs))
	for _, id := range projectIDs {
		if oid, err := bson.ObjectIDFromHex(id); err == nil {
			oids = append(oids, oid)
		}
	}
	return s.storage.CountProjectSteps(ctx, oids)
}

// WorkingSet returns open tasks plus tasks completed since doneSince.
func (s *TaskService) WorkingSet(ctx context.Context, doneSince time.Time) ([]*model.Task, error) {
	return s.storage.FindWorkingSet(ctx, doneSince)
}
