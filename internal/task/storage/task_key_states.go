package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/task/model"
)

// FindTaskStates reads the small projection used for runner folder
// cleanup and for what reviewed tasks wait for. All of it fits in one cursor
// batch.
func (s *MongoStorage) FindTaskStates(ctx context.Context, keys []string, ids []bson.ObjectID) ([]*model.Task, error) {
	if len(keys) == 0 && len(ids) == 0 {
		return nil, nil
	}
	matches := make(bson.A, 0, 2)
	if len(keys) > 0 {
		matches = append(matches, bson.D{{Key: "key", Value: bson.D{{Key: "$in", Value: keys}}}})
	}
	if len(ids) > 0 {
		matches = append(matches, bson.D{{Key: "_id", Value: bson.D{{Key: "$in", Value: ids}}}})
	}
	filter := scoped(ctx, bson.D{{Key: "$or", Value: matches}, {Key: "deletedAt", Value: nil}})
	opts := options.Find().SetLimit(int64(len(keys) + len(ids))).SetBatchSize(waitBatch).
		SetProjection(bson.D{{Key: "key", Value: 1}, {Key: "status", Value: 1}})
	cur, err := s.coll.Find(ctx, filter, opts)
	if err != nil {
		return nil, fmt.Errorf("find runner folder tasks: %w", err)
	}
	var out []*model.Task
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode runner folder tasks: %w", err)
	}
	return out, nil
}
