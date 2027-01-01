package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"iamhero.dev/pkg/mg"
)

// EnsureIndexes creates the required indexes on the task_comments collection.
func (s *CommentMongoStorage) EnsureIndexes(ctx context.Context) error {
	indexes := []mongo.IndexModel{
		// Primary query: list comments for a task in chronological order.
		{
			Keys: bson.D{
				{Key: "tenantID", Value: 1},
				{Key: "taskID", Value: 1},
				{Key: fieldCreatedAt, Value: 1},
			},
		},
		// Soft-delete filtering: find non-deleted comments for a task.
		{
			Keys: bson.D{
				{Key: "tenantID", Value: 1},
				{Key: "taskID", Value: 1},
				{Key: "deletedAt", Value: 1},
			},
		},
		verdictIndex(),
		pointPathIndex(),
		unfiledIndex(),
	}

	_, err := mg.EnsureIndexes(ctx, s.coll, indexes)
	if err != nil {
		return fmt.Errorf("ensure comment indexes: %w", err)
	}
	return nil
}
