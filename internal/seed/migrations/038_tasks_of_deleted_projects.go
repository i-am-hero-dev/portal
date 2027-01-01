package migrations

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.uber.org/zap"

	"iamhero.dev/internal/seed"
	"iamhero.dev/pkg/mg"
)

// TasksOfDeletedProjects soft-deletes the tasks that a deleted project left on
// the lists, before deleting a project took its tasks along. They get the time
// the project was deleted at, so they can be told apart; a re-run finds none.
func TasksOfDeletedProjects(session *mg.Session, log *zap.Logger) seed.Migration {
	return seed.Migration{
		Version:     38,
		Description: "soft-delete the tasks of deleted projects",
		Up: func(ctx context.Context) error {
			cur, err := session.Collection("projects").Find(ctx,
				bson.D{{Key: "deletedAt", Value: bson.D{{Key: "$ne", Value: nil}}}},
				options.Find().SetProjection(bson.D{{Key: "tenantID", Value: 1}, {Key: "deletedAt", Value: 1}}))
			if err != nil {
				return fmt.Errorf("find deleted projects: %w", err)
			}
			var gone []struct {
				ID        bson.ObjectID `bson:"_id"`
				TenantID  string        `bson:"tenantID"` // the index on projectID starts with it
				DeletedAt time.Time     `bson:"deletedAt"`
			}
			if err = cur.All(ctx, &gone); err != nil {
				return fmt.Errorf("decode deleted projects: %w", err)
			}
			var tasks int64
			for _, p := range gone {
				res, err := session.Collection("tasks").UpdateMany(ctx,
					bson.D{{Key: "tenantID", Value: p.TenantID}, {Key: "projectID", Value: p.ID}, {Key: "deletedAt", Value: nil}},
					bson.D{{Key: "$set", Value: bson.D{{Key: "deletedAt", Value: p.DeletedAt}}}})
				if err != nil {
					return fmt.Errorf("delete tasks of project %s: %w", p.ID.Hex(), err)
				}
				tasks += res.ModifiedCount
			}
			log.Info("tasks of deleted projects migration done", zap.Int("projects", len(gone)), zap.Int64("tasks", tasks))
			return nil
		},
	}
}
