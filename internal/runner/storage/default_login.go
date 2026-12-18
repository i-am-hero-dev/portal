package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

// RequestDefault stores the owner's wish to make a profile the runner's
// default login. One request waits at a time: a second replaces the first.
func (s *MongoStorage) RequestDefault(ctx context.Context, id bson.ObjectID, profile string) error {
	filter := mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: id}, {Key: fieldRevokedAt, Value: nil}})
	res, err := s.coll.UpdateOne(ctx, filter, bson.D{{Key: "$set", Value: bson.D{{Key: "setDefault", Value: profile}, {Key: "setDefaultAt", Value: utc.Now()}}}, {Key: "$unset", Value: bson.D{{Key: "defaultResult", Value: ""}}}})
	if err != nil {
		return fmt.Errorf("request default login: %w", err)
	}
	if res.MatchedCount == 0 {
		return errx.NotFound("runner not found")
	}
	return nil
}

// FinishDefault records the runner's answer to the waiting request: the
// request is dropped and the answer kept for the page. It matches on the
// profile that was asked for, so an answer to an older request never
// clears a newer one. It reports whether a request was finished.
func (s *MongoStorage) FinishDefault(ctx context.Context, id bson.ObjectID, res model.DefaultChange) (bool, error) {
	r, err := s.coll.UpdateOne(ctx,
		bson.D{{Key: "_id", Value: id}, {Key: fieldRevokedAt, Value: nil}, {Key: "setDefault", Value: res.Profile}},
		bson.D{
			{Key: "$unset", Value: bson.D{{Key: "setDefault", Value: ""}, {Key: "setDefaultAt", Value: ""}}},
			{Key: "$set", Value: bson.D{{Key: "defaultResult", Value: res}}},
		})
	if err != nil {
		return false, fmt.Errorf("finish default login: %w", err)
	}
	return r.MatchedCount > 0, nil
}
