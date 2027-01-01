// Package storage — subtask_counts.go counts done/total tasks for many
// parents or projects in one query: the "1/3" progress next to parent tasks
// and the "step 2 of 5" of sequential projects in list pages and the API.
package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

var _ task.StatusCounter = (*MongoStorage)(nil)

// CountSubtasks returns done/total of the direct, non-deleted subtasks of
// each parent, keyed by the parent's hex ID. Parents without subtasks are
// absent from the map. It reads all subtasks regardless of completion date:
// the GTD working set only holds tasks finished in the last week, so counting
// from it would report old finished subtasks as missing.
func (s *MongoStorage) CountSubtasks(ctx context.Context, parentIDs []bson.ObjectID) (map[string]model.SubtaskCount, error) {
	return s.countDone(ctx, "parentTaskID", bson.D{{Key: "parentTaskID", Value: bson.D{{Key: "$in", Value: parentIDs}}}}, len(parentIDs))
}

// CountProjectSteps returns done/total top-level, non-deleted tasks per
// project hex ID: the "step 2 of 5" of a sequential project. Subtasks are
// left out because in a sequential project they are part of their parent's
// step, not steps of their own.
func (s *MongoStorage) CountProjectSteps(ctx context.Context, projectIDs []bson.ObjectID) (map[string]model.SubtaskCount, error) {
	return s.countDone(ctx, "projectID", bson.D{
		{Key: "projectID", Value: bson.D{{Key: "$in", Value: projectIDs}}},
		{Key: "parentTaskID", Value: nil},
	}, len(projectIDs))
}

// countDone groups the tenant's non-deleted tasks matching filter by
// groupField and status, and folds the rows into one count per group with
// model.SubtaskCount.Add, so the lists and the task page share one rule for
// what counts. n is the number of IDs in the filter; zero short-circuits to
// an empty map without a query.
func (s *MongoStorage) countDone(ctx context.Context, groupField string, filter bson.D, n int) (map[string]model.SubtaskCount, error) {
	out := map[string]model.SubtaskCount{}
	if n == 0 {
		return out, nil
	}
	match := scoped(ctx, append(filter, bson.E{Key: "deletedAt", Value: nil}))
	pipeline := bson.A{
		bson.D{{Key: "$match", Value: match}},
		bson.D{{Key: "$group", Value: bson.D{
			{Key: "_id", Value: bson.D{{Key: "group", Value: "$" + groupField}, {Key: "status", Value: "$status"}}},
			{Key: "n", Value: bson.D{{Key: "$sum", Value: 1}}},
		}}},
	}
	cur, err := s.coll.Aggregate(ctx, pipeline)
	if err != nil {
		return nil, fmt.Errorf("count tasks by %s: %w", groupField, err)
	}
	var rows []struct {
		ID struct {
			Group  bson.ObjectID `bson:"group"`
			Status string        `bson:"status"`
		} `bson:"_id"`
		N int `bson:"n"`
	}
	if err := cur.All(ctx, &rows); err != nil {
		return nil, fmt.Errorf("decode task counts: %w", err)
	}
	for _, r := range rows {
		c := out[r.ID.Group.Hex()]
		c.Add(r.ID.Status, r.N)
		if c.Total > 0 {
			out[r.ID.Group.Hex()] = c
		}
	}
	return out, nil
}

// CountWorkStatuses implements task.StatusCounter with one query.
func (s *MongoStorage) CountWorkStatuses(ctx context.Context, projectID bson.ObjectID) (map[string]int, error) {
	cur, err := s.coll.Aggregate(ctx, bson.A{
		bson.D{{Key: "$match", Value: scoped(ctx, bson.D{{Key: "projectID", Value: projectID}, {Key: "deletedAt", Value: nil}})}},
		bson.D{{Key: "$group", Value: bson.D{
			{Key: "_id", Value: bson.D{{Key: "status", Value: "$status"}, {Key: heldFromField, Value: "$heldFrom"}}},
			{Key: "n", Value: bson.D{{Key: "$sum", Value: 1}}},
		}}},
	})
	if err != nil {
		return nil, fmt.Errorf("count tasks by status: %w", err)
	}
	var rows []struct {
		Task model.Task `bson:"_id"`
		N    int        `bson:"n"`
	}
	if err := cur.All(ctx, &rows); err != nil {
		return nil, fmt.Errorf("decode task counts by status: %w", err)
	}
	out := make(map[string]int, len(rows))
	for i := range rows {
		out[rows[i].Task.WorkStatus()] += rows[i].N
	}
	return out, nil
}
