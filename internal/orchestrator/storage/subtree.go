package storage

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
)

// Subtree implements orchestrator.WorkEvents.
func (e *Events) Subtree(ctx context.Context, projectID bson.ObjectID, key string) (map[bson.ObjectID]bool, error) {
	rows, err := find[taskmodel.Task](ctx, e.tasks, bson.D{{Key: fieldProject, Value: projectID}, {Key: "deletedAt", Value: nil}}, "key", fieldParent)
	if err != nil {
		return nil, err
	}
	children, out := map[bson.ObjectID][]bson.ObjectID{}, map[bson.ObjectID]bool{}
	var next []bson.ObjectID
	for i := range rows {
		if rows[i].Key == key {
			next = append(next, rows[i].ID)
		}
		if p := rows[i].ParentTaskID; p != nil {
			children[*p] = append(children[*p], rows[i].ID)
		}
	}
	for len(next) > 0 {
		id := next[len(next)-1]
		next = next[:len(next)-1]
		if !out[id] {
			out[id] = true
			next = append(next, children[id]...)
		}
	}
	return out, nil
}

// InSubtree implements orchestrator.WorkEvents. It reads only the task and those above it,
// and ends like Subtree at a deleted one.
func (e *Events) InSubtree(ctx context.Context, projectID bson.ObjectID, key string, taskID bson.ObjectID) (bool, error) {
	seen := map[bson.ObjectID]bool{}
	for id := &taskID; id != nil && !seen[*id]; {
		seen[*id] = true
		rows, err := find[taskmodel.Task](ctx, e.tasks, bson.D{{Key: "_id", Value: *id}, {Key: fieldProject, Value: projectID}, {Key: "deletedAt", Value: nil}}, "key", fieldParent)
		if err != nil || len(rows) == 0 {
			return false, err
		}
		if rows[0].Key == key {
			return true, nil
		}
		id = rows[0].ParentTaskID
	}
	return false, nil
}
