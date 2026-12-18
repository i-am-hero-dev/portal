package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/task/model"
)

// maxClaimedBy caps how many claimed tasks one agent is asked about.
const maxClaimedBy = 50

// ClaimedBy returns the live tasks an actor (token) holds an active claim on
// at now, in the request's tenant and areas. Used by the agent inbox
// (my_messages) to find "my tasks".
func (s *MongoStorage) ClaimedBy(ctx context.Context, actorID string, now time.Time) ([]*model.Task, error) {
	filter := scoped(ctx, bson.D{
		{Key: "deletedAt", Value: nil},
		{Key: "claim.actorID", Value: actorID},
		{Key: "claim.expiresAt", Value: bson.D{{Key: "$gt", Value: now}}},
	})
	cur, err := s.coll.Find(ctx, filter, options.Find().SetLimit(maxClaimedBy))
	if err != nil {
		return nil, fmt.Errorf("find claimed tasks: %w", err)
	}
	var out []*model.Task
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode claimed tasks: %w", err)
	}
	return out, nil
}
