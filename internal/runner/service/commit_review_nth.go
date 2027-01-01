package service

import (
	"context"
	"fmt"
	"slices"

	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
)

var ordinals = []string{"first", "second", "third", "fourth", "fifth"}

// howToGoOn says which silent review of its commit r is, when it counts as one, and how
// another one starts.
func (s *CommitReviewEnds) howToGoOn(ctx context.Context, t *taskmodel.Task, r *model.Run, short string) (string, error) {
	sha := r.CommitReview.SHA
	var runs []*model.Run
	var err error
	report := r.CommitReview.Report
	if report.IsZero() {
		runs, err = s.Runs.EndedReviews(ctx, r.TaskID, sha, 0)
	} else {
		runs, err = s.Runs.ReportRuns(ctx, r.TaskID, report, 0)
	}
	if err != nil {
		return "", fmt.Errorf("load the reviews of %s: %w", r.TaskKey, err)
	}
	comments, err := s.Written.FindByTaskID(ctx, r.TaskID)
	if err != nil {
		return "", fmt.Errorf("load the comments of %s: %w", r.TaskKey, err)
	}
	silent := silentReviews(runs, sha, comments, t)
	// What starts the next one follows from the streak, not from which run of it r is.
	next := "The review is over, another one can start."
	switch {
	case len(silent) < maxNoVerdict:
	case !report.IsZero():
		next = "The review is over. No hosted one starts for this report: give the session_id of an open session."
	default:
		next = "The review is over. A hosted one starts only with start_review, again true and a reason (and a brief when the commit has a verdict); an open session can review too."
	}
	i := slices.IndexFunc(silent, func(x *model.Run) bool { return x.ID == r.ID })
	if i < 0 { // such as one that never began
		return next, nil
	}
	n := len(silent) - i
	which := fmt.Sprintf("It is review number %d of %s without a verdict.", n, short)
	if n <= len(ordinals) {
		which = fmt.Sprintf("It is the %s review of %s without a verdict.", ordinals[n-1], short)
	}
	return which + " " + next, nil
}
