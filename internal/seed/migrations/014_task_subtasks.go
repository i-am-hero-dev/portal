package migrations

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/seed"
	"iamhero.dev/pkg/mg"
)

// TaskSubtasks initialises subtask fields on existing tasks that predate
// Story 3.4. Sets dependencyOrder=0 on tasks that lack the field.
// parentTaskID and blockedBy use omitempty so no backfill is needed.
func TaskSubtasks(session *mg.Session) seed.Migration {
	return seed.Migration{
		Version:     14,
		Description: "initialize subtask fields on existing tasks",
		Up: func(ctx context.Context) error {
			coll := session.Collection("tasks")
			// Set dependencyOrder=0 on all tasks that don't have it.
			_, err := coll.UpdateMany(ctx,
				bson.D{{Key: "dependencyOrder", Value: bson.D{{Key: "$exists", Value: false}}}},
				bson.D{{Key: "$set", Value: bson.D{
					{Key: "dependencyOrder", Value: 0},
				}}},
			)
			if err != nil {
				return fmt.Errorf("backfill dependencyOrder: %w", err)
			}
			return nil
		},
	}
}
