package storage

import (
	"context"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// markLeft marks the events of closed tasks that leave something to do.
func (e *Events) markLeft(ctx context.Context, projectID bson.ObjectID, events []model.Event) error {
	var keys []string
	for i := range events {
		if ev := &events[i]; ev.Kind == model.EventClosed || ev.Kind == model.EventAnswer && taskmodel.IsClosed(ev.Status) {
			keys = append(keys, ev.TaskKey)
		}
	}
	if len(keys) == 0 {
		return nil
	}
	closed, err := find[taskmodel.Task](ctx, e.tasks, append(here(projectID), bson.E{Key: "key", Value: bson.D{{Key: opIn, Value: keys}}}), "key", fieldParent)
	if err != nil {
		return err
	}
	last, err := e.lastOnes(ctx, projectID, closed)
	if err != nil {
		return err
	}
	bare, _, _, err := e.withoutOK(ctx, closed, func(*taskmodel.Task) bool { return true })
	if err != nil {
		return err
	}
	for i := range events {
		ev := &events[i]
		if ev.Kind == model.EventMerged {
			continue // it says itself
		}
		ev.Leaves = bare[ev.TaskKey] || ev.Kind == model.EventClosed && slices.Contains(last, ev.TaskKey)
	}
	return nil
}

func here(projectID bson.ObjectID) bson.D {
	return bson.D{{Key: fieldProject, Value: projectID}, {Key: "deletedAt", Value: nil}}
}

// lastOnes returns the keys of the closed tasks that leave an open task of the
// project without any open subtask or dependency: an epic can be closed then, by
// its own rule.
func (e *Events) lastOnes(ctx context.Context, projectID bson.ObjectID, closed []taskmodel.Task) ([]string, error) {
	ids := make([]bson.ObjectID, 0, len(closed))
	var parents []bson.ObjectID
	for i := range closed {
		ids = append(ids, closed[i].ID)
		if p := closed[i].ParentTaskID; p != nil {
			parents = append(parents, *p)
		}
	}
	open := bson.E{Key: "status", Value: bson.D{{Key: "$nin", Value: taskmodel.ClosedStatuses()}}}
	waiting, err := find[taskmodel.Task](ctx, e.tasks, append(here(projectID), open, bson.E{Key: opOr, Value: bson.A{
		bson.D{{Key: fieldID, Value: bson.D{{Key: opIn, Value: orNone(parents)}}}},
		bson.D{{Key: "dependsOn", Value: bson.D{{Key: opIn, Value: ids}}}},
		bson.D{{Key: "blockedBy", Value: bson.D{{Key: opIn, Value: ids}}}},
	}}), "dependsOn", "blockedBy")
	if err != nil || len(waiting) == 0 {
		return nil, err
	}
	var wants, needed []bson.ObjectID
	for i := range waiting {
		wants = append(wants, waiting[i].ID)
		needed = slices.Concat(needed, waiting[i].DependsOn, waiting[i].BlockedBy)
	}
	// Not only of this project: a dependency can be of another one.
	rest, err := find[taskmodel.Task](ctx, e.tasks, bson.D{{Key: "deletedAt", Value: nil}, open, {Key: opOr, Value: bson.A{
		bson.D{{Key: fieldParent, Value: bson.D{{Key: opIn, Value: wants}}}}, bson.D{{Key: fieldID, Value: bson.D{{Key: opIn, Value: orNone(needed)}}}},
	}}}, fieldParent)
	if err != nil {
		return nil, err
	}
	var out []string
	for i := range waiting {
		w := &waiting[i]
		if slices.ContainsFunc(rest, func(t taskmodel.Task) bool { return waitsFor(w, &t) }) {
			continue
		}
		for j := range closed {
			if waitsFor(w, &closed[j]) {
				out = append(out, closed[j].Key)
			}
		}
	}
	return out, nil
}

// waitsFor says whether t is a subtask or a dependency of w.
func waitsFor(w, t *taskmodel.Task) bool {
	return t.ParentTaskID != nil && *t.ParentTaskID == w.ID || slices.Contains(w.DependsOn, t.ID) || slices.Contains(w.BlockedBy, t.ID)
}

// orNone is an empty list for nil, which $in does not take.
func orNone(ids []bson.ObjectID) []bson.ObjectID {
	if ids == nil {
		return []bson.ObjectID{}
	}
	return ids
}
