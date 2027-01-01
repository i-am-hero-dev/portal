package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/task/model"
)

// NamesByKeys is FindByKeys with only the id, the key and the project of each task:
// a list of hundreds of tasks does not read their texts.
func (s *MongoStorage) NamesByKeys(ctx context.Context, keys []string) ([]*model.Task, error) {
	return s.names(ctx, "key", bson.D{{Key: "$in", Value: keys}})
}

// NamesByIDs is NamesByKeys for ids.
func (s *MongoStorage) NamesByIDs(ctx context.Context, ids []bson.ObjectID) ([]*model.Task, error) {
	return s.names(ctx, "_id", bson.D{{Key: "$in", Value: ids}})
}

func (s *MongoStorage) names(ctx context.Context, field string, in bson.D) ([]*model.Task, error) {
	cur, err := s.coll.Find(ctx, scoped(ctx, bson.D{{Key: field, Value: in}, {Key: "deletedAt", Value: nil}}),
		options.Find().SetProjection(bson.D{{Key: "key", Value: 1}, {Key: "projectID", Value: 1}}).SetBatchSize(1000))
	if err != nil {
		return nil, fmt.Errorf("find the names of tasks: %w", err)
	}
	var out []*model.Task
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode the names of tasks: %w", err)
	}
	return out, nil
}
