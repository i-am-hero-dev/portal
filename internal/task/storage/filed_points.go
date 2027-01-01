package storage

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// fieldFiledPoints is model.Task.FiledPoints.
const fieldFiledPoints = "filedPoints"

const filedPointsIndexName = "one_task_per_filed_point"

// errFiledTwice refuses a second task for a finding of a verdict: the first one was
// written meanwhile, and the next try of the filing finds it.
var errFiledTwice = errx.Conflict("another task has this review finding already, file the verdict again to find it")

// filedTwice: filedPointsIndex refused the write.
func filedTwice(err error) bool {
	var refused mongo.ServerError
	return mongo.IsDuplicateKeyError(err) && errors.As(err, &refused) && refused.HasErrorMessage(filedPointsIndexName)
}

// filedPointsIndex lets one task of a tenant hold a finding of a verdict, a deleted one
// included: a retry files nothing again that a person threw away.
func filedPointsIndex() mongo.IndexModel {
	return mongo.IndexModel{
		Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: fieldFiledPoints, Value: 1}},
		Options: options.Index().SetName(filedPointsIndexName).SetUnique(true).
			SetPartialFilterExpression(bson.D{{Key: fieldFiledPoints, Value: bson.D{{Key: "$exists", Value: true}}}}),
	}
}

// orFiledTwice is errFiledTwice for a write that filedPointsIndex refused, else err.
func orFiledTwice(err error) error {
	if filedTwice(err) {
		return errFiledTwice
	}
	return err
}

// FindByFiledPoints returns the tasks of the tenant that hold one of the keys, newest
// first, whatever became of them. No more tasks than keys can match.
func (s *MongoStorage) FindByFiledPoints(ctx context.Context, keys []string) ([]*model.Task, error) {
	cur, err := s.coll.Find(ctx, scoped(ctx, bson.D{{Key: fieldFiledPoints, Value: bson.D{{Key: "$in", Value: keys}}}}),
		options.Find().SetSort(bson.D{{Key: "createdAt", Value: -1}, {Key: "_id", Value: -1}}))
	if err != nil {
		return nil, fmt.Errorf("find tasks by filed points: %w", err)
	}
	var out []*model.Task
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode tasks by filed points: %w", err)
	}
	return out, nil
}
