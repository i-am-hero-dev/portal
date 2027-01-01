package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/secscan"
	"iamhero.dev/internal/secscan/model"
)

const fieldIDKey = "idKey"

// SetIDKey implements secscan.Store.
func (s *Mongo) SetIDKey(ctx context.Context, projectID bson.ObjectID, old, sealed string) error {
	was := bson.E{Key: fieldIDKey, Value: old}
	if old == "" {
		was.Value = bson.D{{Key: "$exists", Value: false}}
	}
	res, err := s.scans.UpdateOne(ctx, ofProject(ctx, projectID, was), bson.D{{Key: opSet, Value: bson.D{{Key: fieldIDKey, Value: sealed}}}})
	if err != nil {
		return fmt.Errorf("store the key of the path ids: %w", err)
	}
	if res.MatchedCount == 0 {
		return secscan.ErrMoved
	}
	return nil
}

// WithIDKey implements secscan.Store.
func (s *Mongo) WithIDKey(ctx context.Context) ([]model.Scan, error) {
	return s.all(ctx, bson.D{{Key: fieldIDKey, Value: bson.D{{Key: "$exists", Value: true}}}})
}
