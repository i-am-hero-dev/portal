// Package storage — mongo_queries.go provides time-range task queries used
// by the context recovery feature. Extracted from mongo_storage.go to keep
// files under the 255-line limit.
package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/mg"
)

// FindCompletedSince returns tasks that transitioned to "done" after the given timestamp.
// Uses the embedded statusHistory array to find tasks where any entry has
// To="done" and ChangedAt > since. Applies tenant isolation.
func (s *MongoStorage) FindCompletedSince(ctx context.Context, projectID bson.ObjectID, since time.Time) ([]*model.Task, error) {
	filter := scoped(ctx, bson.D{
		{Key: "projectID", Value: projectID},
		{Key: "deletedAt", Value: nil},
		{Key: "statusHistory", Value: bson.D{
			{Key: "$elemMatch", Value: bson.D{
				{Key: "to", Value: model.StatusDone},
				{Key: "changedAt", Value: bson.D{{Key: "$gt", Value: since}}},
			}},
		}},
	})

	return s.findTasks(ctx, filter)
}

// FindCreatedSince returns tasks created after the given timestamp.
// Applies tenant isolation.
func (s *MongoStorage) FindCreatedSince(ctx context.Context, projectID bson.ObjectID, since time.Time) ([]*model.Task, error) {
	filter := scoped(ctx, bson.D{
		{Key: "projectID", Value: projectID},
		{Key: "deletedAt", Value: nil},
		{Key: "createdAt", Value: bson.D{{Key: "$gt", Value: since}}},
	})

	return s.findTasks(ctx, filter)
}

// FindStale returns in-progress tasks whose last status change is older
// than staleDays. A task is considered stale when it has been stuck in
// "in_progress" without any status transitions for the threshold period.
func (s *MongoStorage) FindStale(ctx context.Context, projectID bson.ObjectID, staleDays int) ([]*model.Task, error) {
	threshold := s.timeFn().AddDate(0, 0, -staleDays)

	// Find tasks that are in_progress AND where the most recent statusHistory
	// entry's changedAt is older than the threshold. We match tasks where
	// ALL statusHistory entries are older than threshold (if the last one is
	// newer, the $not condition excludes the task).
	filter := scoped(ctx, bson.D{
		{Key: "projectID", Value: projectID},
		{Key: "status", Value: model.StatusInProgress},
		{Key: "deletedAt", Value: nil},
		{Key: "statusHistory", Value: bson.D{
			{Key: "$not", Value: bson.D{
				{Key: "$elemMatch", Value: bson.D{
					{Key: "changedAt", Value: bson.D{{Key: "$gte", Value: threshold}}},
				}},
			}},
		}},
	})

	return s.findTasks(ctx, filter)
}

// findTasks executes a find query and decodes results into task slices.
func (s *MongoStorage) findTasks(ctx context.Context, filter bson.D) ([]*model.Task, error) {
	cursor, err := s.coll.Find(ctx, filter)
	if err != nil {
		return nil, fmt.Errorf("find tasks: %w", err)
	}
	defer cursor.Close(ctx)

	var tasks []*model.Task
	if err = cursor.All(ctx, &tasks); err != nil {
		return nil, fmt.Errorf("decode tasks: %w", err)
	}
	return tasks, nil
}

// EnsureRecoveryIndexes creates indexes needed by FindCompletedSince,
// FindCreatedSince, and FindStale queries. Called during startup.
func (s *MongoStorage) EnsureRecoveryIndexes(ctx context.Context) error {
	indexes := []mongo.IndexModel{
		{
			Keys: bson.D{
				{Key: "tenantID", Value: 1},
				{Key: "projectID", Value: 1},
				{Key: "statusHistory.changedAt", Value: 1},
			},
		},
		{
			Keys: bson.D{
				{Key: "tenantID", Value: 1},
				{Key: "projectID", Value: 1},
				{Key: "status", Value: 1},
			},
		},
		{
			Keys: bson.D{
				{Key: "tenantID", Value: 1},
				{Key: "projectID", Value: 1},
				{Key: "createdAt", Value: 1},
			},
		},
	}

	_, err := mg.EnsureIndexes(ctx, s.coll, indexes)
	if err != nil {
		return fmt.Errorf("ensure recovery indexes: %w", err)
	}
	return nil
}
