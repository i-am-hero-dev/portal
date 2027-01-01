package migrations

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/seed"
	"iamhero.dev/pkg/mg"
)

// RoutesOfDeletedProjects removes the repo and folder rules whose project is
// deleted or does not exist, left before deleting a project took them along.
// It looks the projects of the rules up and deletes by the ones that are gone,
// so a project added meanwhile keeps its rules; a re-run finds none.
func RoutesOfDeletedProjects(session *mg.Session, log *zap.Logger) seed.Migration {
	return seed.Migration{
		Version:     39,
		Description: "remove the repo and folder rules of deleted projects",
		Up: func(ctx context.Context) error {
			routes := session.Collection("agent_routes")
			var used, live []bson.ObjectID
			if err := routes.Distinct(ctx, "projectID", bson.D{}).Decode(&used); err != nil {
				return fmt.Errorf("read the projects of the rules: %w", err)
			}
			if err := session.Collection("projects").Distinct(ctx, "_id", bson.D{
				{Key: "_id", Value: bson.D{{Key: "$in", Value: used}}}, {Key: "deletedAt", Value: nil},
			}).Decode(&live); err != nil {
				return fmt.Errorf("read the live projects: %w", err)
			}
			alive := make(map[bson.ObjectID]bool, len(live))
			for _, id := range live {
				alive[id] = true
			}
			gone := make([]bson.ObjectID, 0, len(used))
			for _, id := range used {
				if !alive[id] {
					gone = append(gone, id)
				}
			}
			res, err := routes.DeleteMany(ctx, bson.D{{Key: "projectID", Value: bson.D{{Key: "$in", Value: gone}}}})
			if err != nil {
				return fmt.Errorf("remove the rules of deleted projects: %w", err)
			}
			log.Info("rules of deleted projects migration done", zap.Int("projects", len(gone)), zap.Int64("rules", res.DeletedCount))
			return nil
		},
	}
}
