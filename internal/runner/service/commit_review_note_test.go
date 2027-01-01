package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/reaction"
	reactionmocks "iamhero.dev/internal/reaction/mocks"
	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// The note costs reads of GitHub: it is made once, when the run is.
func TestCommitReviews_TheNoteIsReadWhenTheRunIsMade(t *testing.T) {
	s, _, st, _, in := commitSetup(t)
	asked := 0
	in.Note = func(context.Context) string {
		asked++
		return "start at the merge"
	}
	ctx := actor.WithOwner(tenant.Set(t.Context(), "alice"), "bob")

	require.NoError(t, s.Start(ctx, in))
	require.NoError(t, s.Start(ctx, in))

	assert.Equal(t, 1, asked)
	assert.Equal(t, "start at the merge", st.run.CommitReview.Brief)
	assert.True(t, st.run.CommitReview.BriefNote)
}

// A review for the release judges a commit of the default branch: no note is looked up.
func TestHostedRuns_TheNoteIsNotForARelease(t *testing.T) {
	for _, release := range []bool{false, true} {
		s, d, st, _, in := commitSetup(t)
		d.worked = []bson.ObjectID{in.Task.ID}
		runs, _, _, rec := reviewDesk(t)
		tasks := reactionmocks.NewTasks(t)
		tasks.EXPECT().Get(mock.Anything, in.Task.ID).Return(in.Task, nil)
		rec.TaskID, rec.ForRelease = in.Task.ID, release
		d.machines[2].Status.Pipelines = []string{model.SessionPipeline, model.ClaudeCommits}
		h := &HostedRuns{ReviewRuns: runs, Hosted: s, Tasks: tasks, Note: func(context.Context, *taskmodel.Task, string, string) (string, error) {
			return "start at the merge", nil
		}}
		a := &reaction.Attempt{RunID: bson.NewObjectID(), Model: "claude-sonnet-5-6"}
		a.Session = model.ClaudeReviewer(a.RunID)

		require.NoError(t, h.Start(tenant.Set(t.Context(), "alice"), rec, a))

		assert.Equal(t, !release, st.run.CommitReview.BriefNote)
		assert.Equal(t, release, st.run.CommitReview.Brief == "")
	}
}
