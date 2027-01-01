package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/task/model"
)

// FindSubtaskSessionRefs returns only the first session-link targets, with the
// same tenant, area and dependency ordering as FindByParentID.
func (s *MongoStorage) FindSubtaskSessionRefs(ctx context.Context, parent bson.ObjectID, limit int) ([]*model.Task, error) {
	filter := scoped(ctx, bson.D{{Key: "parentTaskID", Value: parent}, {Key: "deletedAt", Value: nil}})
	opts := options.Find().
		SetSort(bson.D{{Key: "dependencyOrder", Value: 1}, {Key: "number", Value: 1}}).
		SetProjection(bson.D{{Key: "_id", Value: 1}, {Key: "key", Value: 1}}).
		SetLimit(int64(limit))
	cur, err := s.coll.Find(ctx, filter, opts)
	if err != nil {
		return nil, fmt.Errorf("find subtask session links: %w", err)
	}
	var refs []*model.Task
	if err := cur.All(ctx, &refs); err != nil {
		return nil, fmt.Errorf("decode subtask session links: %w", err)
	}
	return refs, nil
}
