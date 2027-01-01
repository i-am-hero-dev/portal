package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/task/model"
)

// ListWithoutTier lists the open tasks created before the cutoff that have
// neither a predicted tier nor the owner's, in id order after the given id. It
// spans tenants (the sweep that predicts them has none) and reads only what
// that sweep needs. Do not call it from request handling.
func (s *MongoStorage) ListWithoutTier(ctx context.Context, after bson.ObjectID, before time.Time, limit int) ([]*model.Task, error) {
	cur, err := s.coll.Find(ctx, bson.D{
		{Key: "_id", Value: bson.D{{Key: "$gt", Value: after}}},
		{Key: "deletedAt", Value: nil},
		{Key: "status", Value: bson.D{{Key: opNotIn, Value: model.ClosedStatuses()}}},
		{Key: fieldCreatedAt, Value: bson.D{{Key: "$lt", Value: before}}},
		{Key: "tier.predicted", Value: nil}, // both are unset, never stored empty
		{Key: "tier.owner", Value: nil},
	}, options.Find().SetSort(bson.D{{Key: "_id", Value: 1}}).SetLimit(int64(limit)).SetProjection(bson.D{
		{Key: "tenantID", Value: 1}, {Key: "projectID", Value: 1}, {Key: "key", Value: 1}, {Key: "status", Value: 1},
		{Key: fieldCreatedAt, Value: 1}, {Key: "title", Value: 1}, {Key: "description", Value: 1}, {Key: "scenarios", Value: 1}, {Key: fieldStartedGen, Value: 1},
	}))
	if err != nil {
		return nil, fmt.Errorf("list tasks without a tier: %w", err)
	}
	var out []*model.Task
	if err = cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode tasks without a tier: %w", err)
	}
	return out, nil
}
