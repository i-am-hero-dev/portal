package runner

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
)

// CommitReviewStart starts a hosted Codex session that reviews one commit. The
// ids are chosen before, so that the review in progress names its run and the
// run its review, and a repeated start finds the run.
type CommitReviewStart struct {
	RunID, ReviewID bson.ObjectID
	Task            *taskmodel.Task
	SHA             string
	Report          *taskmodel.Comment // the hand-over without a commit to review; SHA is empty then
	Decision        *taskmodel.Comment // the session answers this decision comment in place of a review; SHA is empty then
	Reading         bson.ObjectID      // the session reads the text of the task under this id; SHA is empty then
	Model           string             // the Claude model that reviews, "" for Codex
	Brief           string             // what to look at beside the usual, "" for nothing
	Measure         bool               // only what Brief asks: the code of the commit has its ok already
	// Note, set instead of Brief, is read only when the run is made; "" = no brief.
	Note    func(context.Context) string
	Release bool // of a main commit, for the release: no round of the task
}

// CodexWorked tells the tasks a hosted Codex session ran on.
type CodexWorked interface {
	CodexWorked(ctx context.Context, taskIDs []bson.ObjectID) ([]bson.ObjectID, error)
}
