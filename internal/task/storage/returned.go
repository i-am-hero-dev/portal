package storage

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

// FindReturnedAnywhere lists the tasks of every tenant that by moved at some time and that are in
// progress, or may be in todo as nobody held them. The task tells which move was the last.
func (s *MongoStorage) FindReturnedAnywhere(by string) func(context.Context) ([]*model.Task, error) {
	return func(ctx context.Context) ([]*model.Task, error) {
		unheld := bson.D{{Key: "status", Value: model.StatusTodo}, {Key: "statusHistory.reason", Value: model.NobodyHoldsIt}}
		return s.findForHold(ctx, bson.D{{Key: "deletedAt", Value: nil}, {Key: "statusHistory.changedBy", Value: by},
			{Key: "$or", Value: bson.A{bson.D{{Key: "status", Value: model.StatusInProgress}}, unheld}}}, "tenantID", "status", "statusHistory")
	}
}
