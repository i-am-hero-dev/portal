package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/mg"
)

// IsRevoked implements apitoken.Storage.
func (s *MongoStorage) IsRevoked(ctx context.Context, id bson.ObjectID) (bool, error) {
	n, err := s.coll.CountDocuments(ctx, mg.MustWithTenant(ctx, ownedBy(ctx, bson.D{
		{Key: "_id", Value: id}, {Key: fieldRevokedAt, Value: bson.D{{Key: "$ne", Value: nil}}},
	})))
	if err != nil {
		return false, fmt.Errorf("look up a revoked api token: %w", err)
	}
	return n > 0, nil
}

// IsRevokedOfOther implements apitoken.Storage.
func (s *MongoStorage) IsRevokedOfOther(ctx context.Context, id bson.ObjectID, me string) (bool, error) {
	n, err := s.coll.CountDocuments(ctx, ofOthers(ctx, me,
		bson.E{Key: "_id", Value: id}, bson.E{Key: fieldRevokedAt, Value: bson.D{{Key: "$ne", Value: nil}}}))
	if err != nil {
		return false, fmt.Errorf("look up a member's revoked api token: %w", err)
	}
	return n > 0, nil
}
