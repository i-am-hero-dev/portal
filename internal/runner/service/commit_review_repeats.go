package service

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// repeats refuses a commit whose last reviews ended without a verdict: one more would cost
// the same and end the same, unless a person gave a reason. A live or stopped run says nothing.
func (s *CommitReviews) repeats(ctx context.Context, t *taskmodel.Task, sha, who string, comments []*taskmodel.Comment) error {
	if runner.AllowedAfterSilence(ctx) || sha == "" { // runs without a commit are counted by their kind
		return nil
	}
	runs, err := s.Runs.EndedReviews(ctx, t.ID, sha, 0) // all: the count goes back to a verdict
	if err != nil {
		return fmt.Errorf("load the reviews of %s: %w", t.Key, err)
	}
	silent := silentReviews(runs, sha, comments, t)
	if len(silent) < maxNoVerdict {
		return nil
	}
	return errx.Conflict(fmt.Sprintf("the last %d hosted runs gave no verdict on %s. The newest stopped at this: %s. The one before it: %s. "+
		"Make a task for the cause. To have the commit reviewed give the session_id of an open %s session, or start a hosted one with again true and a reason (and a brief when the commit has a verdict)",
		len(silent), sha[:min(8, len(sha))], stoppedAt(silent[0]), stoppedAt(silent[1]), who))
}

func stoppedAt(r *model.Run) string {
	var cause string
	if r.CommitReview != nil {
		cause = r.CommitReview.Cause
	}
	return strings.TrimRight(cmp.Or(cause, r.Reason, "no cause was kept"), ". ")
}

// silentReviews are the runs of the commit, newest first, since its newest verdict: that of
// one of the runs, or any on the commit that came before a run started.
func silentReviews(runs []*model.Run, sha string, comments []*taskmodel.Comment, t *taskmodel.Task) []*model.Run {
	var verdictAt time.Time
	for _, c := range taskmodel.ReviewsOn(comments, t, sha) {
		if c.CreatedAt.After(verdictAt) {
			verdictAt = c.CreatedAt
		}
	}
	for i, r := range runs {
		own := slices.ContainsFunc(comments, func(cm *taskmodel.Comment) bool {
			return cm.Review != nil && strings.HasSuffix(cm.AuthorID, "#"+r.ReviewerID())
		})
		if own || !verdictAt.IsZero() && !r.CreatedAt.After(verdictAt) {
			return runs[:i]
		}
	}
	return runs
}
