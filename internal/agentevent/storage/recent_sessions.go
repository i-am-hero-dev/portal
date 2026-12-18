package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/mg"
)

// fieldLastEventAt orders the sessions list (index in indexes.go).
const fieldLastEventAt = "lastEventAt"

// RecentSessions returns the tenant's sessions whose last event is after
// since, newest first. Served by the (tenantID, lastEventAt) index.
func (s *MongoStorage) RecentSessions(ctx context.Context, since time.Time, limit int) ([]model.Session, error) {
	filter := mg.MustWithTenant(ctx, bson.D{{Key: fieldLastEventAt, Value: bson.D{{Key: "$gt", Value: since}}}})
	opts := options.Find().SetSort(bson.D{{Key: fieldLastEventAt, Value: -1}}).SetLimit(int64(limit))
	cur, err := s.sessions.Find(ctx, filter, opts)
	if err != nil {
		return nil, fmt.Errorf("find recent sessions: %w", err)
	}
	var out []model.Session
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode recent sessions: %w", err)
	}
	return out, nil
}
