package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

// silentApart are two silent rounds of the comment with many that do not count between.
func silentApart(taskID, comment bson.ObjectID) []*model.Run {
	round := func(state string) *model.Run {
		return &model.Run{ID: bson.NewObjectID(), TaskID: taskID, State: state, CommitReview: &model.CommitReview{Decision: comment}}
	}
	runs := []*model.Run{round(model.RunFailed)}
	for range 49 {
		runs = append(runs, round(model.RunCancelled))
	}
	return append(runs, round(model.RunFailed))
}

func TestCommitDecision_ExcludedRoundsDoNotResetTheCap(t *testing.T) {
	s, d, st, _, in := commitSetup(t)
	d.machines[1].Status.Pipelines = append(d.machines[1].Status.Pipelines, model.CodexDecisions)
	asked := &taskmodel.Comment{ID: bson.NewObjectID(), Type: taskmodel.CommentDecision, AuthorID: "tok#s1", Body: "A or B?"}
	in.SHA, in.ReviewID, in.Decision = "", bson.NilObjectID, asked
	st.before = silentApart(in.Task.ID, asked.ID)
	require.ErrorContains(t, s.Start(tenant.Set(t.Context(), "alice"), in), "gave no answer to this comment")
	assert.Nil(t, st.run)
}

func TestCommitReviewEnds_ExcludedRoundsDoNotResetTheCap(t *testing.T) {
	ended := &taskmodel.Task{ID: bson.NewObjectID()}
	st, d := newCommitDesk(t), newEndDesk(t, ended)
	st.before = silentApart(ended.ID, bson.NewObjectID())
	last := *st.before[0]
	last.TenantID, st.run = "alice", &last
	s := &CommitReviewEnds{Runs: st.store, Tasks: d.tasks, Reviews: d.reviews, Written: writtenOn(t), Comment: d.comment}
	require.NoError(t, s.RunEnded(t.Context(), "alice", st.run.ID))
	require.Len(t, d.said, 1)
	assert.Contains(t, d.said[0], "No other one starts for this comment")
}
