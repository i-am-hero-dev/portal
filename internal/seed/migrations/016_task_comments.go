package migrations

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"iamhero.dev/internal/seed"
	"iamhero.dev/pkg/mg"
)

// TaskComments creates the task_comments collection and its indexes.
func TaskComments(session *mg.Session) seed.Migration {
	return seed.Migration{
		Version:     16,
		Description: "create task_comments collection and indexes",
		Up: func(ctx context.Context) error {
			coll := session.Collection("task_comments")
			indexes := []mongo.IndexModel{
				// Primary query: list comments for a task in chronological order.
				{
					Keys: bson.D{
						{Key: "tenantID", Value: 1},
						{Key: "taskID", Value: 1},
						{Key: "createdAt", Value: 1},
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
			}
			_, err := mg.EnsureIndexes(ctx, coll, indexes)
			if err != nil {
				return fmt.Errorf("create task_comments indexes: %w", err)
			}
			return nil
		},
	}
}
