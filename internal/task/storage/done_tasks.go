package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/task/model"
)

// FindDoneInProject returns the project's tasks finished in [from, to), the
// newest first, subtasks included, with only their id, key, title and
// completion time. An index narrows it to the done tasks of the tenant.
func (s *MongoStorage) FindDoneInProject(ctx context.Context, projectID bson.ObjectID, from, to time.Time) ([]*model.Task, error) {
	filter := scoped(ctx, bson.D{
		{Key: "projectID", Value: projectID},
		{Key: "deletedAt", Value: nil},
		{Key: "status", Value: model.StatusDone},
		{Key: completedAtField, Value: bson.D{{Key: "$gte", Value: from}, {Key: "$lt", Value: to}}},
	})
	cur, err := s.coll.Find(ctx, filter, options.Find().
		SetProjection(bson.D{{Key: "key", Value: 1}, {Key: titleField, Value: 1}, {Key: completedAtField, Value: 1}}).
		SetSort(bson.D{{Key: completedAtField, Value: -1}}).SetLimit(maxWorkingSet))
	if err != nil {
		return nil, fmt.Errorf("find done tasks: %w", err)
	}
	var out []*model.Task
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode done tasks: %w", err)
	}
	return out, nil
}
