package migrations

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/seed"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

// FirstHandOut marks the tasks from before the first hand-out was stored that somebody
// worked on: they were in progress or in review, or are handed out now. Without it the text of such a task
// would be read as if no work had begun. From now on a hand-out, a run and a claim say it.
func FirstHandOut(session *mg.Session, log *zap.Logger) seed.Migration {
	return seed.Migration{
		Version:     46,
		Description: "tasks that were worked on or handed out before get firstHandOut",
		Up: func(ctx context.Context) error {
			worked := bson.D{{Key: "$in", Value: bson.A{model.StatusInProgress, model.StatusReview}}}
			res, err := session.Collection("tasks").UpdateMany(ctx,
				bson.D{{Key: "firstHandOut", Value: nil}, {Key: "$or", Value: bson.A{
					bson.D{{Key: "status", Value: worked}}, bson.D{{Key: "statusHistory.to", Value: worked}},
					bson.D{{Key: "assignment", Value: bson.D{{Key: "$ne", Value: nil}}}},
				}}},
				bson.D{{Key: "$set", Value: bson.D{{Key: "firstHandOut", Value: model.HandedOut{At: utc.Now()}}}}})
			if err != nil {
				return fmt.Errorf("mark the tasks that were worked on: %w", err)
			}
			log.Info("tasks marked as worked on", zap.Int64("tasks", res.ModifiedCount))
			return nil
		},
	}
}
