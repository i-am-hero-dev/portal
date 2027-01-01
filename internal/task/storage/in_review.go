package storage

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

// FindInReviewAnywhere lists the tasks in review of every tenant, with what tells who
// moved each one there.
func (s *MongoStorage) FindInReviewAnywhere(ctx context.Context) ([]*model.Task, error) {
	return s.findForHold(ctx, bson.D{{Key: "deletedAt", Value: nil}, {Key: "status", Value: model.StatusReview}},
		"tenantID", "status", "statusHistory")
}
