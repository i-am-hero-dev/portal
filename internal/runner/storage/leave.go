package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/mg"
)

// RevokeAll revokes every machine the person in ctx paired in the tenant in ctx.
func (s *MongoStorage) RevokeAll(ctx context.Context, at time.Time) (int, error) {
	res, err := s.coll.UpdateMany(ctx, mg.MustWithOwner(ctx, bson.D{{Key: fieldRevokedAt, Value: nil}}),
		bson.D{{Key: "$set", Value: bson.D{{Key: fieldRevokedAt, Value: at}}}})
	if err != nil {
		return 0, fmt.Errorf("revoke a person's runners: %w", err)
	}
	return int(res.ModifiedCount), nil
}

// LiveOfOwner lists the live runs of the person in ctx in the tenant in ctx.
func (s *RunStorage) LiveOfOwner(ctx context.Context) ([]*model.Run, error) {
	cur, err := s.coll.Find(ctx, mg.MustWithOwner(ctx, bson.D{{Key: "live", Value: true}}))
	if err != nil {
		return nil, fmt.Errorf("find a person's runs: %w", err)
	}
	out := []*model.Run{}
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode a person's runs: %w", err)
	}
	return out, nil
}
