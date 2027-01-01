package migrations

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/seed"
	"iamhero.dev/pkg/mg"
)

// Tasks creates indexes for the tasks and task_counters collections.
func Tasks(session *mg.Session) seed.Migration {
	return seed.Migration{
		Version:     11,
		Description: "create task collection indexes",
		Up: func(ctx context.Context) error {
			tasksColl := session.Collection("tasks")

			indexes := []mongo.IndexModel{
				{
					Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "key", Value: 1}},
					Options: options.Index().
						SetUnique(true).
						SetPartialFilterExpression(bson.D{{Key: "deletedAt", Value: nil}}),
				},
				{
					Keys: bson.D{
						{Key: "tenantID", Value: 1},
						{Key: "projectID", Value: 1},
						{Key: "deletedAt", Value: 1},
					},
				},
			}

			_, err := mg.EnsureIndexes(ctx, tasksColl, indexes)
			if err != nil {
				return fmt.Errorf("create task indexes: %w", err)
			}

			// Counter collection index for atomic per-project numbering.
			counterColl := session.Collection("task_counters")
			counterIndexes := []mongo.IndexModel{
				{
					Keys: bson.D{
						{Key: "tenantID", Value: 1},
						{Key: "projectID", Value: 1},
					},
					Options: options.Index().SetUnique(true),
				},
			}

			_, err = mg.EnsureIndexes(ctx, counterColl, counterIndexes)
			if err != nil {
				return fmt.Errorf("create task counter indexes: %w", err)
			}
			return nil
		},
	}
}
