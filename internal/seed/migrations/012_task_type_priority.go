package migrations

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"iamhero.dev/internal/seed"
	"iamhero.dev/pkg/mg"
)

// TaskTypePriority backfills existing tasks with default type/priority values
// and creates compound indexes for type and priority filtering.
func TaskTypePriority(session *mg.Session) seed.Migration {
	return seed.Migration{
		Version:     12,
		Description: "backfill task type/priority and add indexes",
		Up: func(ctx context.Context) error {
			coll := session.Collection("tasks")

			// Backfill tasks missing the type field or with empty string value.
			_, err := coll.UpdateMany(ctx,
				bson.D{{Key: "type", Value: bson.D{{Key: "$in", Value: bson.A{nil, ""}}}}},
				bson.D{{Key: "$set", Value: bson.D{
					{Key: "type", Value: "chore"},
					{Key: "priority", Value: "medium"},
				}}},
			)
			if err != nil {
				return fmt.Errorf("backfill type/priority: %w", err)
			}

			// Create compound indexes for type and priority filtering.
			indexes := []mongo.IndexModel{
				{
					Keys: bson.D{
						{Key: "tenantID", Value: 1},
						{Key: "projectID", Value: 1},
						{Key: "type", Value: 1},
						{Key: "deletedAt", Value: 1},
					},
				},
				{
					Keys: bson.D{
						{Key: "tenantID", Value: 1},
						{Key: "projectID", Value: 1},
						{Key: "priority", Value: 1},
						{Key: "deletedAt", Value: 1},
					},
				},
			}
			_, err = mg.EnsureIndexes(ctx, coll, indexes)
			if err != nil {
				return fmt.Errorf("create type/priority indexes: %w", err)
			}
			return nil
		},
	}
}
