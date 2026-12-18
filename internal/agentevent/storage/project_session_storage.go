package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/mg"
)

// ProjectSessions groups the routed events of a project by session. Only
// events with projectID are read, and routing sets it only when the sending
// token may see the project's area, so scope is already applied.
func (s *MongoStorage) ProjectSessions(ctx context.Context, projectID bson.ObjectID, since time.Time, limit int) ([]model.ProjectSession, error) {
	match := mg.MustWithTenant(ctx, bson.D{
		{Key: fieldProjectID, Value: projectID},
		{Key: fieldReceivedAt, Value: bson.D{{Key: "$gte", Value: since}}},
	})
	pipe := mongoPipeline(
		bson.D{{Key: "$match", Value: match}},
		bson.D{{Key: "$sort", Value: bson.D{{Key: fieldReceivedAt, Value: 1}}}},
		bson.D{{Key: "$group", Value: bson.D{
			{Key: "_id", Value: "$" + fieldSessionID},
			{Key: "machine", Value: bson.D{{Key: "$last", Value: "$machine"}}},
			{Key: "branch", Value: bson.D{{Key: "$last", Value: "$payload._iamhero.git_branch"}}},
			{Key: "first", Value: bson.D{{Key: "$first", Value: "$" + fieldReceivedAt}}},
			{Key: "last", Value: bson.D{{Key: "$last", Value: "$" + fieldReceivedAt}}},
			{Key: "events", Value: bson.D{{Key: "$sum", Value: 1}}},
			{Key: fieldTaskKey, Value: bson.D{{Key: "$max", Value: "$taskKey"}}},
		}}},
		bson.D{{Key: "$sort", Value: bson.D{{Key: "last", Value: -1}}}},
		bson.D{{Key: "$limit", Value: limit}},
	)
	cur, err := s.events.Aggregate(ctx, pipe)
	if err != nil {
		return nil, fmt.Errorf("project agent sessions: %w", err)
	}
	var out []model.ProjectSession
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode project agent sessions: %w", err)
	}
	return out, nil
}

// mongoPipeline keeps the stage list readable.
func mongoPipeline(stages ...bson.D) []bson.D { return stages }
