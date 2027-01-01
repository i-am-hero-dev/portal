package migrations

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/seed"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/mg"
)

// CancelReasons gives each cancelled task without a reason the one of its last
// status change. The reason was kept only in the history before. A task whose
// last change is not a cancel, or has no reason, stays as it is, and a re-run
// finds nothing to do.
func CancelReasons(session *mg.Session, log *zap.Logger) seed.Migration {
	return seed.Migration{
		Version:     37,
		Description: "copy the reason of cancelled tasks from the status history",
		Up: func(ctx context.Context) error {
			last := bson.D{{Key: "$last", Value: "$statusHistory"}}
			res, err := session.Collection("tasks").UpdateMany(ctx,
				bson.D{
					{Key: "status", Value: model.StatusCancelled},
					{Key: "cancelReason", Value: bson.D{{Key: "$in", Value: bson.A{nil, ""}}}},
					{Key: "$expr", Value: bson.D{{Key: "$let", Value: bson.D{
						{Key: "vars", Value: bson.D{{Key: "last", Value: last}}},
						{Key: "in", Value: bson.D{{Key: "$and", Value: bson.A{
							bson.D{{Key: "$eq", Value: bson.A{"$$last.to", model.StatusCancelled}}},
							bson.D{{Key: "$eq", Value: bson.A{bson.D{{Key: "$type", Value: "$$last.reason"}}, "string"}}},
							bson.D{{Key: "$ne", Value: bson.A{"$$last.reason", ""}}},
						}}}},
					}}}},
					// $last refuses anything but an array.
					{Key: "statusHistory", Value: bson.D{{Key: "$type", Value: "array"}}},
				},
				bson.A{bson.D{{Key: "$set", Value: bson.D{{Key: "cancelReason", Value: bson.D{{Key: "$let", Value: bson.D{
					{Key: "vars", Value: bson.D{{Key: "last", Value: last}}},
					{Key: "in", Value: "$$last.reason"},
				}}}}}}}})
			if err != nil {
				return fmt.Errorf("copy cancel reasons: %w", err)
			}
			log.Info("cancel reasons migration done", zap.Int64("tasks", res.ModifiedCount))
			return nil
		},
	}
}
