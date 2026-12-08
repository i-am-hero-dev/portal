package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"iamhero.dev/internal/auth/model"
	"iamhero.dev/pkg/errx"
)

// AddProvider adds an auth provider to an existing user.
func (s *MongoStorage) AddProvider(ctx context.Context, userID string, provider model.AuthProvider) error {
	oid, err := bson.ObjectIDFromHex(userID)
	if err != nil {
		return errx.Validation("invalid user ID")
	}

	// Pipeline update instead of $push: users created without a provider (e.g.
	// via magic link) can have authProviders stored as null, and $push fails on
	// a null field. $ifNull treats null/missing as an empty array.
	update := mongo.Pipeline{
		{{Key: "$set", Value: bson.D{
			{Key: "authProviders", Value: bson.D{{Key: "$concatArrays", Value: bson.A{
				bson.D{{Key: "$ifNull", Value: bson.A{"$authProviders", bson.A{}}}},
				bson.A{provider},
			}}}},
			{Key: "updatedAt", Value: s.timeFn()},
		}}},
	}

	result, err := s.coll.UpdateByID(ctx, oid, update)
	if err != nil {
		if mongo.IsDuplicateKeyError(err) {
			return errx.Conflict("auth provider already linked to another account")
		}
		return fmt.Errorf("add provider: %w", err)
	}
	if result.MatchedCount == 0 {
		return errx.NotFound("user not found")
	}
	return nil
}
