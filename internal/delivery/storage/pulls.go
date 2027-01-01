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

// WithPR implements delivery.Storage.
func (s *Mongo) WithPR(ctx context.Context, projectID bson.ObjectID, number int) ([]model.Delivery, error) {
	return s.ofProject(ctx, projectID, bson.E{Key: "prs.number", Value: number})
}

// WithPRBranch returns the project's records that have a pull request of the branch, of
// any repo.
func (s *Mongo) WithPRBranch(ctx context.Context, projectID bson.ObjectID, branch string) ([]model.Delivery, error) {
	return s.ofProject(ctx, projectID, bson.E{Key: "prs.branch", Value: branch})
}

// WithHold implements delivery.Storage.
func (s *Mongo) WithHold(ctx context.Context, projectID, holdID bson.ObjectID) ([]model.Delivery, error) {
	return s.ofProject(ctx, projectID, bson.E{Key: "prs.holds.id", Value: holdID})
}

func (s *Mongo) ofProject(ctx context.Context, projectID bson.ObjectID, which bson.E) ([]model.Delivery, error) {
	if tenant.Get(ctx) == "" { // activities ask too, and an unscoped query would cross tenants
		return nil, errx.Unauthorized("no tenant in the context")
	}
	cur, err := s.coll.Find(ctx, mg.WithTenant(ctx, bson.D{{Key: "projectID", Value: projectID}, which}))
	if err != nil {
		return nil, fmt.Errorf("find records by pull request: %w", err)
	}
	var out []model.Delivery
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode records by pull request: %w", err)
	}
	return out, nil
}

// onlyPulls leaves out what grows with the work on a task: who asks for the pull
// requests of hundreds of tasks does not read their commits.
var onlyPulls = bson.D{{Key: "taskID", Value: 1}, {Key: "taskKey", Value: 1}, {Key: "projectID", Value: 1}, {Key: "prs", Value: 1}}

// PullsWithCommits is WithCommits with only the task and the pull requests of each record.
func (s *Mongo) PullsWithCommits(ctx context.Context, shas []string) ([]model.Delivery, error) {
	return s.pulls(ctx, "commits.sha", bson.D{{Key: "$in", Value: shas}}, len(shas))
}

// PullsByTasks is ByTasks with only the task and the pull requests of each record.
func (s *Mongo) PullsByTasks(ctx context.Context, taskIDs []bson.ObjectID) ([]model.Delivery, error) {
	return s.pulls(ctx, "taskID", bson.D{{Key: "$in", Value: taskIDs}}, len(taskIDs))
}

func (s *Mongo) pulls(ctx context.Context, field string, in bson.D, n int) ([]model.Delivery, error) {
	if n == 0 {
		return nil, nil
	}
	cur, err := s.coll.Find(ctx, mg.MustWithTenant(ctx, bson.D{{Key: field, Value: in}}), options.Find().SetProjection(onlyPulls).SetBatchSize(1000))
	if err != nil {
		return nil, fmt.Errorf("find pull requests by %s: %w", field, err)
	}
	var out []model.Delivery
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode pull requests by %s: %w", field, err)
	}
	return out, nil
}
