// Package storage — subtask_counts.go counts done/total tasks for many
// parents or projects in one query: the "1/3" progress next to parent tasks
// and the "step 2 of 5" of sequential projects in list pages and the API.
package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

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
// groupField and counts all and done ones per group. n is the number of IDs
// in the filter; zero short-circuits to an empty map without a query.
func (s *MongoStorage) countDone(ctx context.Context, groupField string, filter bson.D, n int) (map[string]model.SubtaskCount, error) {
	out := map[string]model.SubtaskCount{}
	if n == 0 {
		return out, nil
	}
	// Cancelled tasks are dropped work: left out so "3/4" can still reach 4/4.
	match := scoped(ctx, append(filter, bson.E{Key: "deletedAt", Value: nil},
		bson.E{Key: "status", Value: bson.D{{Key: "$ne", Value: model.StatusCancelled}}}))
	pipeline := bson.A{
		bson.D{{Key: "$match", Value: match}},
		bson.D{{Key: "$group", Value: bson.D{
			{Key: "_id", Value: "$" + groupField},
			{Key: "total", Value: bson.D{{Key: "$sum", Value: 1}}},
			{Key: "done", Value: bson.D{{Key: "$sum", Value: bson.D{{Key: "$cond", Value: bson.A{
				bson.D{{Key: "$eq", Value: bson.A{"$status", model.StatusDone}}}, 1, 0,
			}}}}}},
		}}},
	}
	cur, err := s.coll.Aggregate(ctx, pipeline)
	if err != nil {
		return nil, fmt.Errorf("count tasks by %s: %w", groupField, err)
	}
	var rows []struct {
		ID    bson.ObjectID `bson:"_id"`
		Total int           `bson:"total"`
		Done  int           `bson:"done"`
	}
	if err := cur.All(ctx, &rows); err != nil {
		return nil, fmt.Errorf("decode task counts: %w", err)
	}
	for _, r := range rows {
		out[r.ID.Hex()] = model.SubtaskCount{Done: r.Done, Total: r.Total}
	}
	return out, nil
}
