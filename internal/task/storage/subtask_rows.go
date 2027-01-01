package storage

import (
	"context"
	"fmt"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/task/model"
)

// notInSubtaskRows is notInLists, but of a status change the statuses and the time
// stay: they tell whether a back still holds the task (Task.BackWaits).
var notInSubtaskRows = append(slices.DeleteFunc(slices.Clone(notInLists), func(f string) bool { return f == "statusHistory" }),
	fieldSearchTokens, "statusHistory.changedBy", "statusHistory.actorType", "statusHistory.actorName", "statusHistory.reason",
	"statusHistory.auto", "statusHistory.sentBackAt", "statusHistory.movedFor", "statusHistory.conflictBack",
	"statusHistory.questions")

// FindSubtaskRows is FindByParentID without the fields that no row shows: of a
// parent with many subtasks those are most of the answer.
func (s *MongoStorage) FindSubtaskRows(ctx context.Context, parentID bson.ObjectID) ([]*model.Task, error) {
	filter := scoped(ctx, bson.D{{Key: "parentTaskID", Value: parentID}, {Key: "deletedAt", Value: nil}})
	cur, err := s.coll.Find(ctx, filter, options.Find().
		SetSort(bson.D{{Key: "dependencyOrder", Value: 1}, {Key: "number", Value: 1}}).
		SetProjection(project(notInSubtaskRows, 0)).
		SetBatchSize(maxWorkingSet+1)) // in one answer, like the working set
	if err != nil {
		return nil, fmt.Errorf("find subtask rows: %w", err)
	}
	var out []*model.Task
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode subtask rows: %w", err)
	}
	return out, nil
}
