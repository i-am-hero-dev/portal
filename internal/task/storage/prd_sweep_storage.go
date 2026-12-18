package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/task/model"
)

// recheckStates and recheckStatuses say which reviewed tasks get a second look
// when the PRD changes: a verdict that still stands on an open task. A task the
// owner decided on (skipped, reversed), one still pending, and one that is
// finished or cancelled are left alone.
var (
	recheckStates   = bson.A{model.PRDReviewFits, model.PRDReviewPartly, model.PRDReviewNotNow}
	recheckStatuses = bson.A{model.StatusTodo, model.StatusInProgress, model.StatusSomeday}
)

// PRDReviewedProjects lists, across all tenants, the projects that have an open
// task whose verdict was judged against a PRD. It is the worker's starting
// point: the worker has no tenant, so this is the one query that spans them,
// and it returns only ids. Everything after it runs with the tenant set.
func (s *MongoStorage) PRDReviewedProjects(ctx context.Context) ([]model.PRDReviewProject, error) {
	cur, err := s.coll.Aggregate(ctx, bson.A{
		bson.D{{Key: "$match", Value: bson.D{
			{Key: "deletedAt", Value: nil},
			{Key: "prdReview.prdAt", Value: bson.D{{Key: "$type", Value: "date"}}},
			{Key: "prdReview.state", Value: bson.D{{Key: "$in", Value: recheckStates}}},
			{Key: "status", Value: bson.D{{Key: "$in", Value: recheckStatuses}}},
		}}},
		bson.D{{Key: "$group", Value: bson.D{{Key: "_id", Value: bson.D{{Key: "t", Value: "$tenantID"}, {Key: "p", Value: "$projectID"}}}}}},
	})
	if err != nil {
		return nil, fmt.Errorf("list reviewed projects: %w", err)
	}
	var rows []struct {
		ID struct {
			T string        `bson:"t"`
			P bson.ObjectID `bson:"p"`
		} `bson:"_id"`
	}
	if err = cur.All(ctx, &rows); err != nil {
		return nil, fmt.Errorf("read reviewed projects: %w", err)
	}
	out := make([]model.PRDReviewProject, 0, len(rows))
	for _, r := range rows {
		out = append(out, model.PRDReviewProject{TenantID: r.ID.T, ProjectID: r.ID.P})
	}
	return out, nil
}

// StalePRDReviews lists up to limit open tasks of the project whose verdict,
// and any proposal after it, was judged against a PRD older than prdAt.
func (s *MongoStorage) StalePRDReviews(ctx context.Context, projectID bson.ObjectID, prdAt time.Time, limit int64) ([]*model.Task, error) {
	filter, err := scopedChecked(ctx, bson.D{
		{Key: "projectID", Value: projectID}, {Key: "deletedAt", Value: nil},
		{Key: "prdReview.state", Value: bson.D{{Key: "$in", Value: recheckStates}}},
		{Key: "status", Value: bson.D{{Key: "$in", Value: recheckStatuses}}},
		{Key: "prdReview.prdAt", Value: bson.D{{Key: "$lt", Value: prdAt}}},
		// $not $gte also matches a task with no proposal yet.
		{Key: "prdReview.proposal.prdAt", Value: bson.D{{Key: "$not", Value: bson.D{{Key: "$gte", Value: prdAt}}}}},
	})
	if err != nil {
		return nil, err
	}
	cur, err := s.coll.Find(ctx, filter, options.Find().SetLimit(limit))
	if err != nil {
		return nil, fmt.Errorf("find stale PRD reviews: %w", err)
	}
	var out []*model.Task
	if err = cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("read stale PRD reviews: %w", err)
	}
	return out, nil
}

// ProposePRDReview stores a proposal on the review of run gen. It writes only
// while that review is still the one on the task, and never touches the
// verdict, the status or the text.
func (s *MongoStorage) ProposePRDReview(ctx context.Context, taskID bson.ObjectID, gen string, p *model.PRDProposal) (bool, error) {
	filter, err := scopedChecked(ctx, bson.D{
		{Key: "_id", Value: taskID}, {Key: "deletedAt", Value: nil}, {Key: "prdReview.gen", Value: gen},
		{Key: "prdReview.state", Value: bson.D{{Key: "$in", Value: recheckStates}}},
	})
	if err != nil {
		return false, err
	}
	res, err := s.coll.UpdateOne(ctx, filter, bson.D{{Key: "$set", Value: bson.D{{Key: "prdReview.proposal", Value: p}}}})
	if err != nil {
		return false, fmt.Errorf("propose PRD review: %w", err)
	}
	return res.MatchedCount > 0, nil
}

// PRDReviewedSince lists, across all tenants, the tasks whose review ended or
// whose proposal was made since the given time. It feeds the daily digest,
// which then groups them by tenant and writes one note per tenant.
func (s *MongoStorage) PRDReviewedSince(ctx context.Context, since time.Time) ([]*model.Task, error) {
	cur, err := s.coll.Find(ctx, bson.D{
		{Key: "deletedAt", Value: nil},
		{Key: "$or", Value: bson.A{
			bson.D{{Key: "prdReview.at", Value: bson.D{{Key: "$gte", Value: since}}}},
			bson.D{{Key: "prdReview.proposal.at", Value: bson.D{{Key: "$gte", Value: since}}}},
		}},
	}, options.Find().SetLimit(500))
	if err != nil {
		return nil, fmt.Errorf("find reviewed tasks: %w", err)
	}
	var out []*model.Task
	if err = cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("read reviewed tasks: %w", err)
	}
	return out, nil
}
