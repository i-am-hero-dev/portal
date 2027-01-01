package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/mg"
)

// WorkedOn returns the sessions that ever held one of the tasks, those of
// every member of the tenant: the caller decides whom it may tell what.
func (s *MongoStorage) WorkedOn(ctx context.Context, taskIDs []bson.ObjectID) ([]model.Session, error) {
	if len(taskIDs) == 0 {
		return nil, nil
	}
	var ids []string
	if err := s.intervals.Distinct(ctx, fieldSessionID,
		mg.MustWithTenant(ctx, bson.D{{Key: fieldTaskID, Value: bson.D{{Key: "$in", Value: taskIDs}}}, noReview})).Decode(&ids); err != nil {
		return nil, fmt.Errorf("find who held the tasks: %w", err)
	}
	if len(ids) == 0 {
		return nil, nil
	}
	cur, err := s.sessions.Find(ctx, mg.MustWithTenant(ctx, bson.D{{Key: fieldSessionID, Value: bson.D{{Key: "$in", Value: ids}}}}))
	if err != nil {
		return nil, fmt.Errorf("find the sessions that held the tasks: %w", err)
	}
	var out []model.Session
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode the sessions that held the tasks: %w", err)
	}
	return out, nil
}
