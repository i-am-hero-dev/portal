package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"iamhero.dev/pkg/mg"
)

// EnsureIndexes creates the required indexes on the planning_runs collection.
// Two compound indexes support the primary query patterns:
// 1. Active run lookup by task (for conflict detection).
// 2. Listing runs by project sorted by recency (for dashboard views).
func (s *PlanningRunMongoStorage) EnsureIndexes(ctx context.Context) error {
	indexes := []mongo.IndexModel{
		{
			// Active run lookup: find non-terminal runs for a specific task.
			Keys: bson.D{
				{Key: "tenantID", Value: 1},
				{Key: "taskID", Value: 1},
				{Key: "status", Value: 1},
			},
		},
		{
			// Project listing: list recent runs for a project.
			Keys: bson.D{
				{Key: "tenantID", Value: 1},
				{Key: "projectID", Value: 1},
				{Key: "createdAt", Value: -1},
			},
		},
	}

	_, err := mg.EnsureIndexes(ctx, s.coll, indexes)
	if err != nil {
		return fmt.Errorf("ensure planning run indexes: %w", err)
	}
	return nil
}
