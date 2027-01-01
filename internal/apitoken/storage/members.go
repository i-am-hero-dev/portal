package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/apitoken"
	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/pkg/mg"
)

// ofOthers matches the keys other members made in the tenant. Run and
// assistant keys are the hub's own and end by themselves.
func ofOthers(ctx context.Context, me string, extra ...bson.E) bson.D {
	return mg.MustWithTenant(ctx, append(bson.D{
		{Key: "userID", Value: bson.D{{Key: "$nin", Value: bson.A{me, nil, ""}}}},
		{Key: fieldRunID, Value: bson.D{{Key: "$exists", Value: false}}},
		{Key: "purpose", Value: bson.D{{Key: "$ne", Value: apitoken.PurposeAssistant}}},
	}, extra...))
}

func othersActive(ctx context.Context, me string, extra ...bson.E) bson.D {
	return ofOthers(ctx, me, append(extra, bson.E{Key: fieldRevokedAt, Value: nil})...)
}

// FindActiveOfOthers implements apitoken.Storage.
func (s *MongoStorage) FindActiveOfOthers(ctx context.Context, me string) ([]*model.Token, error) {
	cur, err := s.coll.Find(ctx, othersActive(ctx, me), options.Find().SetSort(bson.D{{Key: "createdAt", Value: -1}}))
	if err != nil {
		return nil, fmt.Errorf("find members' api tokens: %w", err)
	}
	var out []*model.Token
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode members' api tokens: %w", err)
	}
	return out, nil
}

// RevokeOfOther implements apitoken.Storage.
func (s *MongoStorage) RevokeOfOther(ctx context.Context, id bson.ObjectID, me string, at time.Time) error {
	res, err := s.coll.UpdateOne(ctx, othersActive(ctx, me, bson.E{Key: "_id", Value: id}), bson.D{{Key: "$set", Value: bson.D{{Key: fieldRevokedAt, Value: at}}}})
	if err != nil {
		return fmt.Errorf("revoke a member's api token: %w", err)
	}
	if res.MatchedCount == 0 {
		return apitoken.ErrTokenNotFound
	}
	return nil
}
