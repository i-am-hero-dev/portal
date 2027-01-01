package mcpserver

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// errOutsideChange says how to post what is right in such a back.
var errOutsideChange = errx.Validation("this back is outside the change of this task: every point that can send the task back names in where only files that the reviewed change does not touch. Nothing was stored. " +
	"Code that a merge of the default branch brought in belongs to its own task: leave it out, or put it into follow_ups as a should or a nit, without unfixed and harm. " +
	"When this change, or how it resolved a conflict, causes the fault, or the change leaves something out, name in where the file of the change that causes or needs it, and post again")

// insideChange refuses a back of a hosted review that is only about files outside the
// change it reviews. For any other reviewer the files are not known.
func (s *Server) insideChange(ctx context.Context, r *taskmodel.Review) error {
	tok := tokenhandlers.TokenFromContext(ctx)
	if s.hosted == nil || r.Verdict != taskmodel.ReviewBack || tok == nil || !tok.IsReviewer() || tok.ReviewID == "" {
		return nil
	}
	runID, err := bson.ObjectIDFromHex(tok.RunID)
	if err != nil {
		return nil //nolint:nilerr // no run, so no files are known
	}
	files, err := s.hosted.ChangedFiles(ctx, runID)
	if err != nil {
		return err
	}
	if r.OutsideChange(files) {
		return errOutsideChange
	}
	return nil
}
