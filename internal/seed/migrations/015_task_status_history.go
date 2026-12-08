package migrations

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/seed"
	"iamhero.dev/pkg/mg"
)

// TaskStatusHistory initialises the statusHistory array on existing tasks
// that predate Story 3.5. Sets an empty array on tasks that lack the field.
func TaskStatusHistory(session *mg.Session) seed.Migration {
	return seed.Migration{
		Version:     15,
		Description: "initialize statusHistory on existing tasks",
		Up: func(ctx context.Context) error {
			coll := session.Collection("tasks")
			_, err := coll.UpdateMany(ctx,
				bson.D{{Key: "statusHistory", Value: bson.D{{Key: "$exists", Value: false}}}},
				bson.D{{Key: "$set", Value: bson.D{
					{Key: "statusHistory", Value: bson.A{}},
				}}},
			)
			if err != nil {
				return fmt.Errorf("backfill statusHistory: %w", err)
			}
			return nil
		},
	}
}
