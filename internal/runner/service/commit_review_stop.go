package service

import (
	"context"
	"errors"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/pkg/tenant"
)

// Stop ends the run of a review that nobody waits for any more. One that is
// over stays as it is, and so does any run that was not started for this review:
// a session id that names a run can come from anybody.
func (s *CommitReviews) Stop(ctx context.Context, reviewID, runID bson.ObjectID, reason string) error {
	r, err := s.Runs.Get(ctx, tenant.MustGet(ctx), runID)
	if errors.Is(err, runner.ErrRunNotFound) || err == nil && (r.CommitReview == nil || r.CommitReview.ReviewID != reviewID) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.asReviewRuns().Stop(ctx, tenant.MustGet(ctx), runID, reason)
}

func (s *CommitReviews) asReviewRuns() *ReviewRuns {
	return &ReviewRuns{Runs: s.Runs, Workflows: s.Workflows, Plan: s.Plan, Log: s.Log, Now: s.Now}
}

// SetCommitReviews adds the storage, the workflows and the allowance of the run
// service to r. Call it after SetEntitlements.
func (s *Runs) SetCommitReviews(r *CommitReviews) {
	r.Runs, r.Workflows, r.Plan, r.Log, r.Now = s.cfg.Runs, s.cfg.Workflows, s.plan, s.cfg.Log, s.timeFn
	s.commitReviews = r
}

// CommitReviews are the hosted reviews of a commit, nil when they were not set.
func (s *Runs) CommitReviews() *CommitReviews { return s.commitReviews }
