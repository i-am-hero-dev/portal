package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"iamhero.dev/internal/runner/model"
)

// ClaimWaitingPush marks the run's current waiting transition as pushed
// (pushedWaitingAt = waitingAt) in one conditional update, so two activities
// racing for the same transition cannot both win (HERO-235). The filter
// compares the two fields with $expr; the update is a pipeline because it
// copies one field into another.
func (s *RunStorage) ClaimWaitingPush(ctx context.Context, tenantID string, id bson.ObjectID) (bool, error) {
	filter := bson.D{
		{Key: "_id", Value: id}, {Key: "tenantID", Value: tenantID}, {Key: fieldState, Value: model.RunWaiting},
		{Key: "waitingAt", Value: bson.D{{Key: "$type", Value: "date"}}},
		{Key: "$expr", Value: bson.D{{Key: "$ne", Value: bson.A{bson.D{{Key: "$ifNull", Value: bson.A{"$pushedWaitingAt", nil}}}, "$waitingAt"}}}},
	}
	update := mongo.Pipeline{{{Key: "$set", Value: bson.D{{Key: "pushedWaitingAt", Value: "$waitingAt"}}}}}
	res, err := s.coll.UpdateOne(ctx, filter, update)
	if err != nil {
		return false, fmt.Errorf("claim waiting push: %w", err)
	}
	return res.ModifiedCount == 1, nil
}

// ReleaseWaitingPush clears the claim so a retried activity may claim again.
func (s *RunStorage) ReleaseWaitingPush(ctx context.Context, tenantID string, id bson.ObjectID) error {
	_, err := s.coll.UpdateOne(ctx,
		bson.D{{Key: "_id", Value: id}, {Key: "tenantID", Value: tenantID}},
		bson.D{{Key: "$unset", Value: bson.D{{Key: "pushedWaitingAt", Value: ""}}}})
	if err != nil {
		return fmt.Errorf("release waiting push: %w", err)
	}
	return nil
}
