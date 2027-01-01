package service

import (
	"context"
	"errors"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/tenant"
)

// ChangedFiles are the files that the change under review in this run touches, nil when
// they are not known: the run reviews no commit, or its runner did not say.
func (s *CommitReviews) ChangedFiles(ctx context.Context, runID bson.ObjectID) ([]string, error) {
	r, err := s.Runs.Get(ctx, tenant.MustGet(ctx), runID)
	if errors.Is(err, runner.ErrRunNotFound) || err == nil && r.CommitReview == nil {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return r.CommitReview.Files, nil
}

// reviewFiles is the change of the run by a report that names the files of its review.
// Only a run that reviews a commit has them. An empty list says that they are not known.
func reviewFiles(prev *model.Run, rep *runner.Report) bson.D {
	if rep.ReviewFiles == nil || prev.CommitReview == nil || prev.CommitReview.SHA == "" {
		return nil
	}
	return bson.D{{Key: model.ReviewFilesField, Value: rep.ReviewFiles}}
}
