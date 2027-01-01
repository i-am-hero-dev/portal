package storage

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

// RequestRemove queues a removal on a non-revoked runner of the
// caller; the same path twice is kept once (the last discard wins).
func (s *MongoStorage) RequestRemove(ctx context.Context, id bson.ObjectID, req model.RemoveRequest, last time.Time) error {
	filter := mg.MustWithOwner(ctx, bson.D{{Key: "_id", Value: id}, {Key: fieldRevokedAt, Value: nil}})
	// One update (an aggregation pipeline): drop any request for the same
	// path and append this one, so a double click queues it once.
	pipeline := mongo.Pipeline{{{Key: "$set", Value: bson.D{
		{Key: "remove", Value: replacePath("$remove", req.Path, req)},
		{Key: fieldRemoveAsked, Value: replacePath("$"+fieldRemoveAsked, req.Path, model.RemoveAsk{Path: req.Path, At: utc.Now(), Last: last})},
	}}}}
	res, err := s.coll.UpdateOne(ctx, filter, pipeline)
	if err != nil {
		return fmt.Errorf("request remove: %w", err)
	}
	if res.MatchedCount == 0 {
		return errx.NotFound("runner not found")
	}
	return nil
}

const fieldRemoveAsked = "removeAsked"

// replacePath is the list without its entry for path, and with entry at the end.
// $literal: a path is data, also when it starts with a dollar sign.
func replacePath(list, path string, entry any) bson.D {
	return bson.D{{Key: "$concatArrays", Value: bson.A{
		bson.D{{Key: "$filter", Value: bson.D{
			{Key: "input", Value: bson.D{{Key: "$ifNull", Value: bson.A{list, bson.A{}}}}},
			{Key: "cond", Value: bson.D{{Key: "$ne", Value: bson.A{"$$this.path", bson.D{{Key: "$literal", Value: path}}}}}},
		}}},
		bson.A{bson.D{{Key: "$literal", Value: entry}}},
	}}}
}

// EndRemove forgets answered requests. One asked again meanwhile has another time
// and stays.
func (s *MongoStorage) EndRemove(ctx context.Context, id bson.ObjectID, answered []model.RemoveAsk) error {
	if len(answered) == 0 {
		return nil
	}
	which := make(bson.A, 0, len(answered))
	for _, a := range answered {
		which = append(which, bson.D{{Key: "path", Value: a.Path}, {Key: "at", Value: a.At}})
	}
	if _, err := s.coll.UpdateOne(ctx, bson.D{{Key: "_id", Value: id}},
		bson.D{{Key: "$pull", Value: bson.D{{Key: fieldRemoveAsked, Value: bson.D{{Key: "$or", Value: which}}}}}}); err != nil {
		return fmt.Errorf("end remove: %w", err)
	}
	return nil
}

// TakeRemove returns and clears the queued removals of a runner (by id
// from its token), so each request is handed over once.
func (s *MongoStorage) TakeRemove(ctx context.Context, id bson.ObjectID) ([]model.RemoveRequest, error) {
	var r model.Runner
	err := s.coll.FindOneAndUpdate(ctx,
		bson.D{{Key: "_id", Value: id}, {Key: fieldRevokedAt, Value: nil}, {Key: "remove.0", Value: bson.D{{Key: opExists, Value: true}}}},
		bson.D{{Key: opUnset, Value: bson.D{{Key: "remove", Value: ""}}}}).Decode(&r)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("take remove: %w", err)
	}
	return r.Remove, nil
}
