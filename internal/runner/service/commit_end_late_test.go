package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	svcmocks "iamhero.dev/internal/runner/service/mocks"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
)

func TestCommitReviewEnds_TheHoldGoesWhileTheCauseIsRead(t *testing.T) {
	for name, hold := range map[string]*taskmodel.ReviewHold{
		"a verdict or end_review": nil,
		"a newer head":            {ID: bson.NewObjectID(), SHA: reviewedSHA},
	} {
		t.Run(name, func(t *testing.T) {
			s, st, d := commitEnd(t)
			trail := svcmocks.NewEndTrail(t)
			trail.EXPECT().EndTrail(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, *model.Run) ([]model.SessionEvent, error) {
				now := *d.task
				now.ReviewHold = hold
				d.task = &now
				return nil, nil
			}).Once()
			s.Trail = trail

			require.NoError(t, s.RunEnded(t.Context(), "alice", st.run.ID))
			assert.Empty(t, d.said)
			assert.Zero(t, st.marked)
			assert.Empty(t, d.ended)
			assert.Empty(t, st.run.CommitReview.Cause, "a run that may have a verdict keeps its reason")
		})
	}
}

func TestCommitReviewEnds_AnAnswerThatComesDuringTheReadsSaysNothing(t *testing.T) {
	s, st, d := silentEnds(t)["decision"]()
	answered := false
	written := taskmocks.NewCommentStorage(t)
	written.EXPECT().FindByTaskID(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, bson.ObjectID) ([]*taskmodel.Comment, error) {
		if !answered {
			return nil, nil
		}
		return []*taskmodel.Comment{{Type: taskmodel.CommentDecision, AuthorID: "tok#" + model.CommitReviewer(st.run.ID)}}, nil
	})
	s.Written = written
	st.onDecisionRuns = func() { answered = true }

	require.NoError(t, s.RunEnded(t.Context(), "alice", st.run.ID))
	assert.Empty(t, d.said)
	assert.Zero(t, st.marked)
}

// A verdict is stored before its hold is cleared: ending the review here would make it late.
func TestCommitReviewEnds_AStoredVerdictWithItsHoldSaysNothing(t *testing.T) {
	s, st, d := commitEnd(t)
	written := taskmocks.NewCommentStorage(t)
	verdict := &taskmodel.Comment{Review: &taskmodel.Review{SHA: reviewedSHA}, AuthorID: "tok#" + st.run.ReviewerID()}
	written.EXPECT().FindByTaskID(mock.Anything, mock.Anything).Return([]*taskmodel.Comment{verdict}, nil)
	s.Written = written

	require.NoError(t, s.RunEnded(t.Context(), "alice", st.run.ID))
	assert.Empty(t, d.said)
	assert.Zero(t, st.marked)
	assert.Empty(t, d.ended)
	assert.Empty(t, st.run.CommitReview.Cause)
}
