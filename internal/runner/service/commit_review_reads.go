package service

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// Reads reports whether Codex is the one to read the work of t: a machine of the
// person in ctx hosts such reviews, also one that is off for some hours, and Codex did
// none of the work.
func (s *CommitReviews) Reads(ctx context.Context, t *taskmodel.Task) (bool, error) {
	rn, err := seenLast(ctx, s.Machines, model.CodexPipeline, model.CodexCommits)
	if err != nil || rn == nil || s.Now().Sub(*rn.LastSeenAt) > reaction.CodexTime {
		return false, err
	}
	worked, _, err := s.codexWorked(ctx, t)
	return !worked, err
}

// codexWorked also returns the comments of the task.
func (s *CommitReviews) codexWorked(ctx context.Context, t *taskmodel.Task) (bool, []*taskmodel.Comment, error) {
	worked, err := s.Worked.CodexWorked(ctx, []bson.ObjectID{t.ID})
	if err != nil {
		return false, nil, fmt.Errorf("load the runs of %s: %w", t.Key, err)
	}
	comments, err := s.Comments.FindByTaskID(ctx, t.ID)
	if err != nil {
		return false, nil, fmt.Errorf("load the comments of %s: %w", t.Key, err)
	}
	return len(worked) > 0 || taskmodel.WorkedByCodex(t, comments), comments, nil
}
