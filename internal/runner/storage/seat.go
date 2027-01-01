package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/pkg/mg"
)

// SetSeat puts person on the active runner id and takes them off the others.
// The new one is written first: a stop in between leaves two choices of the
// person's own, never none.
func (s *MongoStorage) SetSeat(ctx context.Context, id bson.ObjectID, person string) error {
	res, err := s.coll.UpdateOne(ctx, mg.MustWithOwner(ctx, bson.D{{Key: "_id", Value: id}, {Key: fieldRevokedAt, Value: nil}}),
		bson.D{{Key: "$addToSet", Value: bson.D{{Key: "seats", Value: person}}}})
	if err != nil {
		return fmt.Errorf("choose a person's computer: %w", err)
	}
	if res.MatchedCount == 0 {
		return runner.ErrNotFound
	}
	_, err = s.coll.UpdateMany(ctx, mg.MustWithOwner(ctx, bson.D{{Key: "_id", Value: bson.D{{Key: "$ne", Value: id}}}, {Key: "seats", Value: person}}),
		bson.D{{Key: "$pull", Value: bson.D{{Key: "seats", Value: person}}}})
	if err != nil {
		return fmt.Errorf("leave a person's earlier computer: %w", err)
	}
	return nil
}
