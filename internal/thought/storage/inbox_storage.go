// Package storage — inbox_storage.go lists unprocessed thoughts (the inbox).
package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/thought/model"
	"iamhero.dev/pkg/mg"
)

// FindUnprocessed returns the tenant's thoughts that are not crystallized
// yet and not deleted, newest first.
func (s *MongoStorage) FindUnprocessed(ctx context.Context, limit int64) ([]*model.Thought, error) {
	if err := denyScoped(ctx); err != nil {
		return nil, err
	}
	filter := mg.MustWithTenant(ctx, bson.D{
		{Key: "status", Value: bson.D{{Key: "$ne", Value: model.StatusCrystallized}}},
		{Key: "deletedAt", Value: bson.D{{Key: "$exists", Value: false}}},
	})
	opts := options.Find().SetSort(bson.D{{Key: "createdAt", Value: -1}}).SetLimit(limit)
	cur, err := s.coll.Find(ctx, filter, opts)
	if err != nil {
		return nil, fmt.Errorf("find inbox: %w", err)
	}
	out := make([]*model.Thought, 0)
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode inbox: %w", err)
	}
	return out, nil
}

// CountUnprocessed counts what FindUnprocessed would list, up to limit,
// without loading the thoughts.
func (s *MongoStorage) CountUnprocessed(ctx context.Context, limit int64) (int64, error) {
	if err := denyScoped(ctx); err != nil {
		return 0, err
	}
	filter := mg.MustWithTenant(ctx, bson.D{
		{Key: "status", Value: bson.D{{Key: "$ne", Value: model.StatusCrystallized}}},
		{Key: "deletedAt", Value: bson.D{{Key: "$exists", Value: false}}},
	})
	n, err := s.coll.CountDocuments(ctx, filter, options.Count().SetLimit(limit))
	if err != nil {
		return 0, fmt.Errorf("count inbox: %w", err)
	}
	return n, nil
}
