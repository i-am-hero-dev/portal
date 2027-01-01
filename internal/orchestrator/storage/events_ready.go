package storage

import (
	"context"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	taskmodel "iamhero.dev/internal/task/model"
)

// unblocked adds the tasks that waited for one that was closed, which may be of
// another project.
func (e *Events) unblocked(ctx context.Context, q *orchestrator.EventQuery, own []string, ready map[bson.ObjectID]time.Time, todo map[bson.ObjectID]*taskmodel.Task) error {
	some := bson.D{{Key: opExists, Value: true}}
	waiting, err := find[taskmodel.Task](ctx, e.tasks, bson.D{
		{Key: fieldProject, Value: q.ProjectID}, {Key: "deletedAt", Value: nil}, {Key: "status", Value: bson.D{{Key: opIn, Value: bson.A{taskmodel.StatusTodo, taskmodel.StatusHold}}}},
		{Key: opOr, Value: bson.A{bson.D{{Key: "dependsOn.0", Value: some}}, bson.D{{Key: "blockedBy.0", Value: some}}}},
	}, taskFields...)
	if err != nil || len(waiting) == 0 {
		return err
	}
	var ids []bson.ObjectID
	for i := range waiting {
		ids = slices.Concat(ids, waiting[i].DependsOn, waiting[i].BlockedBy)
	}
	over, err := find[taskmodel.Task](ctx, e.tasks, bson.D{
		{Key: fieldID, Value: bson.D{{Key: opIn, Value: ids}}}, {Key: "statusHistory.changedAt", Value: bson.D{{Key: opGte, Value: q.Since}}},
	}, "status", "statusHistory")
	if err != nil {
		return err
	}
	closed := map[bson.ObjectID]time.Time{}
	for i := range over {
		if at := lastClosed(&over[i], own); inside(q, at) {
			closed[over[i].ID] = at
		}
	}
	for i := range waiting {
		t := &waiting[i]
		if !waits(q, t) {
			continue
		}
		for _, id := range slices.Concat(t.DependsOn, t.BlockedBy) {
			if at, ok := closed[id]; ok && at.After(ready[t.ID]) {
				ready[t.ID], todo[t.ID] = at, t
			}
		}
	}
	return nil
}

// blocked returns which of the tasks depend on an open one.
func (e *Events) blocked(ctx context.Context, tasks map[bson.ObjectID]*taskmodel.Task) (map[bson.ObjectID]bool, error) {
	out := map[bson.ObjectID]bool{}
	ids := make([]bson.ObjectID, 0, len(tasks))
	for _, t := range tasks {
		ids = append(ids, slices.Concat(t.DependsOn, t.BlockedBy)...)
	}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := find[taskmodel.Task](ctx, e.tasks, bson.D{{Key: fieldID, Value: bson.D{{Key: opIn, Value: ids}}}, {Key: "deletedAt", Value: nil}}, "status")
	if err != nil {
		return nil, err
	}
	for i := range rows {
		if taskmodel.IsClosed(rows[i].Status) {
			continue
		}
		passed := (&taskmodel.HeldReason{Kind: taskmodel.HeldTask, TaskID: rows[i].ID}).ID()
		for id, t := range tasks {
			// The owner lifted the hold of this one although it is open: no longer blocked.
			if slices.Contains(t.HeldPassed, passed) {
				continue
			}
			if slices.Contains(t.DependsOn, rows[i].ID) || slices.Contains(t.BlockedBy, rows[i].ID) {
				out[id] = true
			}
		}
	}
	return out, nil
}

// readyAgain is when the date of each task came, its last hold ended or the last of what it
// waited for, its subtasks included, was closed, whichever is the latest. The tasks wait for nothing now.
func (e *Events) readyAgain(ctx context.Context, tasks []*taskmodel.Task) (map[bson.ObjectID]time.Time, error) {
	out := map[bson.ObjectID]time.Time{}
	if len(tasks) == 0 {
		return out, nil
	}
	var ids []bson.ObjectID
	own := make([]bson.ObjectID, 0, len(tasks))
	for _, t := range tasks {
		own = append(own, t.ID)
		out[t.ID] = holdEnded(t)
		if t.DeferUntil != nil && t.DeferUntil.After(out[t.ID]) {
			out[t.ID] = *t.DeferUntil
		}
		ids = slices.Concat(ids, t.DependsOn, t.BlockedBy)
	}
	rows, err := find[taskmodel.Task](ctx, e.tasks, bson.D{{Key: "deletedAt", Value: nil}, {Key: opOr, Value: bson.A{
		bson.D{{Key: fieldParent, Value: bson.D{{Key: opIn, Value: own}}}}, bson.D{{Key: fieldID, Value: bson.D{{Key: opIn, Value: orNone(ids)}}}},
	}}}, "status", "statusHistory", fieldParent)
	if err != nil {
		return nil, err
	}
	for i := range rows {
		w := &rows[i]
		for _, t := range tasks {
			var at time.Time
			if slices.Contains(t.DependsOn, w.ID) || slices.Contains(t.BlockedBy, w.ID) {
				at = waitOver(w, taskmodel.IsClosed)
			}
			if w.ParentTaskID != nil && *w.ParentTaskID == t.ID {
				if sub := waitOver(w, holdsNoParent); sub.After(at) {
					at = sub
				}
			}
			if at.After(out[t.ID]) {
				out[t.ID] = at
			}
		}
	}
	return out, nil
}

// holdsNoParent: a task does not wait for a subtask with this status.
func holdsNoParent(s string) bool { return taskmodel.IsClosed(s) || s == taskmodel.StatusSomeday }

// waitOver is when nobody had to wait for the task any more: when it got from a status that
// is not over to one that is. A move between two that are, such as done and cancelled, is no
// end of a wait. Zero while it is not over.
func waitOver(t *taskmodel.Task, over func(string) bool) time.Time {
	if !over(t.Status) {
		return time.Time{}
	}
	for i := len(t.StatusHistory) - 1; i >= 0; i-- {
		if !over(t.StatusHistory[i].From) {
			return t.StatusHistory[i].ChangedAt
		}
	}
	return time.Time{}
}

// NextDue implements orchestrator.Events.
func (e *Events) NextDue(ctx context.Context, projectID bson.ObjectID, after time.Time) (time.Time, error) {
	later := bson.D{{Key: "$gt", Value: after}}
	open := bson.E{Key: "status", Value: bson.D{{Key: "$nin", Value: taskmodel.ClosedStatuses()}}}
	rows, err := find[taskmodel.Task](ctx, e.tasks, bson.D{
		{Key: fieldProject, Value: projectID}, {Key: "deletedAt", Value: nil},
		{Key: opOr, Value: bson.A{
			bson.D{{Key: "assignment.expiresAt", Value: later}, open}, bson.D{{Key: "deferUntil", Value: later}, open},
			bson.D{{Key: "reviewHold.expiresAt", Value: later}}, // also of a closed task
			bson.D{{Key: "reading.expiresAt", Value: later}, {Key: "reading.outcome", Value: nil}, {Key: "reading.ended", Value: nil}, open},
			bson.D{{Key: "reading.readableAt", Value: later}, {Key: "reading.noReader", Value: true}, open},
		}},
	}, "assignment.expiresAt", "reviewHold.expiresAt", "deferUntil", "reading")
	if err != nil {
		return time.Time{}, err
	}
	first, err := e.nextStep(ctx, projectID, after)
	soonest := func(at time.Time) {
		if at.After(after) && (first.IsZero() || at.Before(first)) {
			first = at
		}
	}
	for i := range rows {
		if a := rows[i].Assignment; a != nil {
			soonest(a.ExpiresAt)
		}
		if r := rows[i].ReviewHold; r != nil {
			soonest(r.ExpiresAt)
		}
		if r := rows[i].Reading; r != nil && r.NoReader && r.ReadableAt != nil {
			soonest(*r.ReadableAt)
		} else if r != nil && r.Outcome == "" && r.Ended == "" {
			soonest(r.ExpiresAt)
		}
		if d := rows[i].DeferUntil; d != nil {
			soonest(*d)
		}
	}
	return first, err
}
