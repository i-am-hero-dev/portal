package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
)

// FindAllActive lists every tenant's runners that are not revoked. It is for
// the waiter's background jobs, which run with no session and so no tenant; a
// page or an API call never uses it (they list the session tenant's runners).
func (s *MongoStorage) FindAllActive(ctx context.Context) ([]*model.Runner, error) {
	cur, err := s.coll.Find(ctx, bson.D{{Key: fieldRevokedAt, Value: nil}})
	if err != nil {
		return nil, fmt.Errorf("list all active runners: %w", err)
	}
	var out []*model.Runner
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("read all active runners: %w", err)
	}
	return out, nil
}
