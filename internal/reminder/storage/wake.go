package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
)

const fieldOwnerTold = "ownerTold"

// ClaimOwner implements reminder.Storage.
func (s *MongoStorage) ClaimOwner(ctx context.Context, id bson.ObjectID) (bool, error) {
	return s.setOwnerTold(ctx, id, true)
}

// ReleaseOwner implements reminder.Storage.
func (s *MongoStorage) ReleaseOwner(ctx context.Context, id bson.ObjectID) error {
	_, err := s.setOwnerTold(ctx, id, false)
	return err
}

func (s *MongoStorage) setOwnerTold(ctx context.Context, id bson.ObjectID, told bool) (bool, error) {
	filter, err := tenantFilter(ctx, bson.D{{Key: "_id", Value: id}, {Key: fieldOwnerTold, Value: bson.D{{Key: "$ne", Value: told}}}})
	if err != nil {
		return false, err
	}
	res, err := s.coll.UpdateOne(ctx, filter, bson.D{{Key: "$set", Value: bson.D{{Key: fieldOwnerTold, Value: told}}}})
	if err != nil {
		return false, fmt.Errorf("mark the owner as told: %w", err)
	}
	return res.ModifiedCount == 1, nil
}
