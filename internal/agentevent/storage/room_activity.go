package storage

import (
	"context"
	"fmt"
	"regexp"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/mg"
)

// IntervalsForProject returns the task intervals of the project's tasks
// that are open or ended at or after since: "which sessions held a task of
// this project lately". The project is given by its key; its tasks' keys
// are "<KEY>-<number>", an anchored pattern the (tenantID, taskKey, from)
// index serves.
func (s *MongoStorage) IntervalsForProject(ctx context.Context, projectKey string, since time.Time) ([]model.Interval, error) {
	filter := bson.D{
		{Key: fieldTaskKey, Value: bson.D{{Key: "$regex", Value: "^" + regexp.QuoteMeta(projectKey) + "-[0-9]+$"}}},
		{Key: "$or", Value: bson.A{
			bson.D{{Key: "to", Value: bson.D{{Key: opExists, Value: false}}}},
			bson.D{{Key: "to", Value: bson.D{{Key: "$gte", Value: since}}}},
		}},
	}
	return s.findIntervals(ctx, filter)
}

// SessionProjects returns the ids of the projects whose rules caught events
// of the session since the time (the index on session and receive time).
func (s *MongoStorage) SessionProjects(ctx context.Context, sessionID string, since time.Time) ([]bson.ObjectID, error) {
	filter := mg.MustWithTenant(ctx, bson.D{
		{Key: fieldSessionID, Value: sessionID},
		{Key: fieldReceivedAt, Value: bson.D{{Key: "$gte", Value: since}}},
		{Key: fieldProjectID, Value: bson.D{{Key: opExists, Value: true}}},
	})
	var ids []bson.ObjectID
	if err := s.events.Distinct(ctx, fieldProjectID, filter).Decode(&ids); err != nil {
		return nil, fmt.Errorf("session projects: %w", err)
	}
	return ids, nil
}
