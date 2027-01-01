package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

// A report has no commit, so nothing is written on the comment of its verdict: storage
// refuses an empty commit, which would refuse every later start on the task.
func TestNameLastCommit_AReportHasNone(t *testing.T) {
	id := bson.NewObjectID()
	s := &HandoffService{} // no verdict storage: a write would panic
	said := []*model.Comment{{ID: id, Review: &model.Review{Verdict: model.ReviewBack, Report: bson.NewObjectID()}}}
	require.NoError(t, s.nameLastCommit(context.Background(), &model.Task{VerdictCommit: &model.VerdictCommit{CommentID: id}}, said))
	assert.Empty(t, said[0].Review.SHA)
}

// A verdict that came after the caller found the report unanswered refuses the start.
func TestStartReview_AVerdictCameSinceTheReportWasRead(t *testing.T) {
	k := &model.Task{ID: bson.NewObjectID(), Key: "DEMO-1", Status: model.StatusReview, VerdictCommit: &model.VerdictCommit{ReviewID: bson.NewObjectID()}}
	s, _ := storedHandoffs(t, k) // the storage expects no write
	_, err := s.StartReview(testCtx(), k.ID.Hex(), &task.ReviewStartInput{Report: bson.NewObjectID(), Reviewer: "Codex"})
	require.ErrorIs(t, err, task.ErrHandoffChanged)
}
