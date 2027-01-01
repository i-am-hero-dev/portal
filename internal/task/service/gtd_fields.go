// Package service — gtd_fields.go applies the GTD scheduling fields
// (defer, due, flag) and keeps CompletedAt in sync with the done status.
package service

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/gtd"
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
	oldDefer, oldDue := t.DeferUntil, t.DueAt
	if in.DeferUntil != nil {
		d, err := ParseDate(*in.DeferUntil)
		if err != nil {
			return err
		}
		t.DeferUntil = d
	}
	if err := applyDeferReason(t, in.DeferReason); err != nil {
		return err
	}
	if in.DueAt != nil {
		d, err := ParseDate(*in.DueAt)
		if err != nil {
			return err
		}
		t.DueAt = d
	}
	// Only a change of the dates is checked: a task that has such dates already
	// can still be edited.
	if !sameTime(oldDefer, t.DeferUntil) || !sameTime(oldDue, t.DueAt) {
		if err := checkDeferBeforeDue(t); err != nil {
			return err
		}
	}
	if in.Flagged != nil {
		t.Flagged = *in.Flagged
	}
	return nil
}

// applyCreateGTDFields sets defer/due/flag on a new task.
func applyCreateGTDFields(t *model.Task, in *task.CreateInput) error {
	deferUntil, err := ParseDate(in.DeferUntil)
	if err != nil {
		return err
	}
	due, err := ParseDate(in.DueAt)
	if err != nil {
		return err
	}
	t.DeferUntil, t.DueAt, t.Flagged = deferUntil, due, in.Flagged
	if !in.DatesCopied {
		if err := checkDeferBeforeDue(t); err != nil {
			return err
		}
	}
	return applyDeferReason(t, &in.DeferReason)
}

// checkDeferBeforeDue refuses dates that hide the task until it is overdue. A
// due date without a time lasts the whole day, so defer and due on one day fit.
func checkDeferBeforeDue(t *model.Task) error {
	if t.DeferUntil == nil || !gtd.IsOverdue(t.DueAt, *t.DeferUntil) {
		return nil
	}
	return task.ErrDeferAfterDue.Wrap(fmt.Errorf("defer %s, due %s", showDate(*t.DeferUntil), showDate(*t.DueAt)))
}

// showDate is the date, with the time in UTC when it has one.
func showDate(at time.Time) string {
	if at = at.UTC(); at.Equal(at.Truncate(24 * time.Hour)) {
		return at.Format(time.DateOnly)
	}
	return at.Format("2006-01-02 15:04 UTC")
}

func sameTime(a, b *time.Time) bool {
	return a == b || (a != nil && b != nil && a.Equal(*b))
}

// maxDeferReason keeps the reason a short line in the project's list.
const maxDeferReason = 200

// applyDeferReason sets why the task waits, after its defer date was set. nil
// keeps the reason. Removing the date removes the reason too, also when a form
// sent both fields with the reason as it was; a new reason without a date is an
// error, so it is not lost without a word.
func applyDeferReason(t *model.Task, reason *string) error {
	if reason != nil {
		r := strings.Join(strings.Fields(*reason), " ") // one line
		if utf8.RuneCountInString(r) > maxDeferReason {
			return task.ErrDeferReasonTooLong
		}
		if r != "" && t.DeferUntil == nil && r != t.DeferReason {
			return task.ErrDeferReasonNoDate
		}
		t.DeferReason = r
	}
	if t.DeferUntil == nil {
		t.DeferReason = ""
	}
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

// WorkingSetForLists is WorkingSet without the long texts and histories that
// no list of tasks shows unless need asks for them.
func (s *TaskService) WorkingSetForLists(ctx context.Context, doneSince time.Time, need model.ListNeeds) ([]*model.Task, error) {
	if st, ok := s.storage.(interface {
		FindWorkingSetForLists(ctx context.Context, doneSince time.Time, need model.ListNeeds) ([]*model.Task, error)
	}); ok {
		return st.FindWorkingSetForLists(ctx, doneSince, need)
	}
	return s.storage.FindWorkingSet(ctx, doneSince)
}

// WorkingSetSlim is WorkingSet with only the fields the GTD views read; use
// it to count, never to display.
func (s *TaskService) WorkingSetSlim(ctx context.Context, doneSince time.Time) ([]*model.Task, error) {
	if st, ok := s.storage.(interface {
		FindWorkingSetSlim(ctx context.Context, doneSince time.Time) ([]*model.Task, error)
	}); ok {
		return st.FindWorkingSetSlim(ctx, doneSince)
	}
	return s.storage.FindWorkingSet(ctx, doneSince)
}

// VisibleIDs returns which of the task ids exist and are visible to the
// session (see task.VisibleIDs); the storage must support the lookup.
func (s *TaskService) VisibleIDs(ctx context.Context, ids []bson.ObjectID) (map[bson.ObjectID]bool, error) {
	st, ok := s.storage.(interface {
		FindVisibleIDs(ctx context.Context, ids []bson.ObjectID) (map[bson.ObjectID]bool, error)
	})
	if !ok {
		return nil, fmt.Errorf("this storage cannot look up ids in bulk")
	}
	return st.FindVisibleIDs(ctx, ids)
}
