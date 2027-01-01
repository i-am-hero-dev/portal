// Package storage — mongo_stale.go provides MongoDB queries for the stale task
// detection feature. Uses the denormalized lastStatusChangeAt field for
// index-backed queries instead of $arrayElemAt on StatusHistory.
package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// FindStaleByStatus returns tasks in the given status where lastStatusChangeAt
// is older than the cutoff time. Uses the denormalized field for index-backed
// queries — NOT $arrayElemAt on StatusHistory (can't use indexes).
func (s *MongoStorage) FindStaleByStatus(
	ctx context.Context, projectID bson.ObjectID, status string, olderThan time.Time,
) ([]*model.Task, error) {
	filter := scoped(ctx, bson.D{
		{Key: "projectID", Value: projectID},
		{Key: "status", Value: status},
		{Key: "lastStatusChangeAt", Value: bson.D{{Key: "$lt", Value: olderThan}}},
		{Key: "deletedAt", Value: nil},
	})

	return s.findTasks(ctx, filter)
}

// MarkStale atomically sets staleAt and daysSinceLastChange on a task.
// Uses targeted $set to avoid overwriting any other task fields — this is
// a cross-domain write from the agent domain into the task collection.
func (s *MongoStorage) MarkStale(
	ctx context.Context, taskID bson.ObjectID, staleAt time.Time, daysSinceLastChange int,
) error {
	filter := scoped(ctx, bson.D{
		{Key: "_id", Value: taskID},
		{Key: "deletedAt", Value: nil},
	})
	update := bson.D{
		{Key: "$set", Value: bson.D{
			{Key: "staleAt", Value: staleAt},
			{Key: "daysSinceLastChange", Value: daysSinceLastChange},
			{Key: "updatedAt", Value: s.timeFn()},
		}},
		nextRev(),
	}

	result, err := s.coll.UpdateOne(ctx, filter, update)
	if err != nil {
		return fmt.Errorf("mark task stale: %w", err)
	}
	if result.MatchedCount == 0 {
		return errx.NotFound("mark task stale: task not found")
	}
	return nil
}

// ClearStale atomically removes staleAt and daysSinceLastChange from a task.
// Called when a stale task receives activity (status change, comment, snooze).
func (s *MongoStorage) ClearStale(ctx context.Context, taskID bson.ObjectID) error {
	filter := scoped(ctx, bson.D{
		{Key: "_id", Value: taskID},
		{Key: "deletedAt", Value: nil},
	})
	update := bson.D{
		{Key: "$unset", Value: bson.D{
			{Key: "staleAt", Value: ""},
			{Key: "daysSinceLastChange", Value: ""},
		}},
		{Key: "$set", Value: bson.D{
			{Key: "updatedAt", Value: s.timeFn()},
		}},
		nextRev(),
	}

	result, err := s.coll.UpdateOne(ctx, filter, update)
	if err != nil {
		return fmt.Errorf("clear task stale: %w", err)
	}
	if result.MatchedCount == 0 {
		return errx.NotFound("clear task stale: task not found")
	}
	return nil
}

// FindStaleByProject returns all stale tasks in a project (where staleAt is set),
// sorted by daysSinceLastChange descending so the most stale tasks appear first.
func (s *MongoStorage) FindStaleByProject(
	ctx context.Context, projectID bson.ObjectID,
) ([]*model.Task, error) {
	filter := scoped(ctx, bson.D{
		{Key: "projectID", Value: projectID},
		{Key: "staleAt", Value: bson.D{{Key: "$exists", Value: true}}},
		{Key: "deletedAt", Value: nil},
	})

	opts := options.Find().SetSort(bson.D{{Key: "daysSinceLastChange", Value: -1}})
	cursor, err := s.coll.Find(ctx, filter, opts)
	if err != nil {
		return nil, fmt.Errorf("find stale by project: %w", err)
	}
	defer cursor.Close(ctx)

	var tasks []*model.Task
	if err = cursor.All(ctx, &tasks); err != nil {
		return nil, fmt.Errorf("decode stale tasks: %w", err)
	}
	return tasks, nil
}
