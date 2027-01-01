package storage

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

const findingIndexName = "one_task_per_finding"

// errFindingTwice refuses a second task for a finding of an epic QA round.
var errFindingTwice = errx.Conflict("this QA finding has a task already, perhaps a deleted one, so no second one is created")

// findingTwice: findingIndex refused the write.
func findingTwice(err error) bool {
	var refused mongo.ServerError
	return mongo.IsDuplicateKeyError(err) && errors.As(err, &refused) && refused.HasErrorMessage(findingIndexName)
}

// orFindingTwice is errFindingTwice for a write that findingIndex refused, else err.
func orFindingTwice(err error) error {
	if findingTwice(err) {
		return errFindingTwice
	}
	return err
}

// findingIndex makes a finding of an epic QA round one task per tenant. Deleted tasks
// count too: what the owner deleted is not filed again.
func findingIndex() mongo.IndexModel {
	return mongo.IndexModel{
		Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "finding", Value: 1}},
		Options: options.Index().SetName(findingIndexName).SetUnique(true).
			SetPartialFilterExpression(bson.D{{Key: "finding", Value: bson.D{{Key: "$exists", Value: true}}}}),
	}
}

// FindByFinding is the task of the tenant in ctx with the finding key, a deleted one too,
// or task.ErrTaskNotFound.
func (s *MongoStorage) FindByFinding(ctx context.Context, key string) (*model.Task, error) {
	var t model.Task
	err := s.coll.FindOne(ctx, scoped(ctx, bson.D{{Key: "finding", Value: key}})).Decode(&t)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, task.ErrTaskNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find the task of a finding: %w", err)
	}
	return &t, nil
}
