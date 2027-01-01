package service

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// reportText is the hand-over under review, as it was when the review started.
func reportText(c *taskmodel.Comment) string {
	return fmt.Sprintf("\nThe report under review, comment %s of %s\n%s\n", c.ID.Hex(), stamp(c.CreatedAt), c.Body)
}

// silentReport refuses one more run for a report whose last runs gave no verdict.
func (s *CommitReviews) silentReport(ctx context.Context, t *taskmodel.Task, report bson.ObjectID, comments []*taskmodel.Comment) error {
	if runner.AllowedAfterSilence(ctx) {
		return nil
	}
	runs, err := s.Runs.ReportRuns(ctx, t.ID, report, 0) // all: back to a verdict
	if err != nil {
		return fmt.Errorf("load the reviews of %s: %w", t.Key, err)
	}
	if silent := silentReviews(runs, "", comments, t); len(silent) >= maxNoVerdict {
		return errx.Conflict(fmt.Sprintf("the last %d hosted runs gave no verdict on the report. The newest stopped at this: %s. Make a task for the cause, and give the session_id of an open session", len(silent), stoppedAt(silent[0])))
	}
	return nil
}
