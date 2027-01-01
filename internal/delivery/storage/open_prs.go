package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// WithOpenPRs returns every record of the project that has an open pull request,
// with its branches, pull requests and auto-merge entries only, the oldest record first.
func (s *Mongo) WithOpenPRs(ctx context.Context, projectID bson.ObjectID) ([]model.Delivery, error) {
	return s.openPRs(ctx, bson.E{Key: "projectID", Value: projectID})
}

// OpenPRsOf is WithOpenPRs for the given tasks.
func (s *Mongo) OpenPRsOf(ctx context.Context, taskIDs []bson.ObjectID) ([]model.Delivery, error) {
	if len(taskIDs) == 0 {
		return nil, nil
	}
	return s.openPRs(ctx, bson.E{Key: "taskID", Value: bson.D{{Key: "$in", Value: taskIDs}}})
}

func (s *Mongo) openPRs(ctx context.Context, of bson.E) ([]model.Delivery, error) {
	if tenant.Get(ctx) == "" {
		return nil, errx.Unauthorized("no tenant in the context")
	}
	filter := mg.WithTenant(ctx, bson.D{of, {Key: "prs.state", Value: model.PROpen}})
	fields := bson.D{{Key: "taskID", Value: 1}, {Key: "taskKey", Value: 1}, {Key: "projectID", Value: 1}, {Key: "branches", Value: 1}, {Key: "prs", Value: 1}, {Key: "autoMerges", Value: 1}}
	cur, err := s.coll.Find(ctx, filter, options.Find().SetSort(bson.D{{Key: "_id", Value: 1}}).SetProjection(fields))
	if err != nil {
		return nil, fmt.Errorf("find records with an open pull request: %w", err)
	}
	var out []model.Delivery
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode records with an open pull request: %w", err)
	}
	return out, nil
}
