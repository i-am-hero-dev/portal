package storage

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// Stored says whether the tenant has a comment of this id, on any task and also a deleted
// one: a writer under a chosen id then does not write it again. A merge may have moved it.
func (s *CommentMongoStorage) Stored(ctx context.Context, id bson.ObjectID) (bool, error) {
	if tenant.Get(ctx) == "" { // an activity calls it: an error, never a panic
		return false, errx.Unauthorized("no tenant in the context")
	}
	err := s.coll.FindOne(ctx, mg.WithTenant(ctx, bson.D{{Key: "_id", Value: id}}), options.FindOne().SetProjection(bson.D{{Key: "_id", Value: 1}})).Err()
	if errors.Is(err, mongo.ErrNoDocuments) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("find a comment by its id: %w", err)
	}
	return true, nil
}
