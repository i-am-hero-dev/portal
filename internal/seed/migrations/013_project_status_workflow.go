package migrations

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/seed"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/mg"
)

// ProjectStatusWorkflow backfills all existing projects with the default
// status workflow in settings.statusWorkflow. Projects created after
// Story 3.3 receive the workflow automatically via the service layer.
func ProjectStatusWorkflow(session *mg.Session) seed.Migration {
	return seed.Migration{
		Version:     13,
		Description: "backfill project status workflow in settings",
		Up: func(ctx context.Context) error {
			coll := session.Collection("projects")

			defaultWF := taskmodel.DefaultWorkflow()
			_, err := coll.UpdateMany(ctx,
				bson.D{{Key: "settings.statusWorkflow", Value: bson.D{{Key: "$exists", Value: false}}}},
				bson.D{{Key: "$set", Value: bson.D{
					{Key: "settings.statusWorkflow", Value: defaultWF},
				}}},
			)
			if err != nil {
				return fmt.Errorf("backfill status workflow: %w", err)
			}
			return nil
		},
	}
}
