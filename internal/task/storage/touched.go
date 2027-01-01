package storage

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

// TouchedSince returns the tasks of all tenants that changed since then, the deleted ones
// too, with their parents alone. A job that makes up for lost events starts from them.
func (s *MongoStorage) TouchedSince(ctx context.Context, since time.Time) ([]*model.Task, error) {
	return s.findAnywhere(ctx, bson.D{{Key: "updatedAt", Value: bson.D{{Key: "$gte", Value: since}}}}, "tenantID", "parentTaskID")
}
