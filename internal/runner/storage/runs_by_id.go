package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/mg"
)

// ListByIDs returns the session tenant's runs with these ids, in no order;
// an id without a run is left out.
func (s *RunStorage) ListByIDs(ctx context.Context, ids []bson.ObjectID) ([]*model.Run, error) {
	filter := mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: bson.D{{Key: "$in", Value: ids}}}})
	cur, err := s.coll.Find(ctx, filter)
	if err != nil {
		return nil, fmt.Errorf("find runs by id: %w", err)
	}
	var out []*model.Run
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode runs by id: %w", err)
	}
	return out, nil
}
