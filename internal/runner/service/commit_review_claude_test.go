package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/reaction"
	reactionmocks "iamhero.dev/internal/reaction/mocks"
	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

func TestHostedRuns_AClaudeSessionReadsTheWorkOfCodex(t *testing.T) {
	s, d, st, plan, in := commitSetup(t)
	d.worked = []bson.ObjectID{in.Task.ID}
	runs, old, _, rec := reviewDesk(t)
	tasks := reactionmocks.NewTasks(t)
	tasks.EXPECT().Get(mock.Anything, in.Task.ID).Return(in.Task, nil)
	rec.TaskID = in.Task.ID
	h := &HostedRuns{ReviewRuns: runs, Hosted: s, Tasks: tasks}
	ctx := tenant.Set(t.Context(), "alice")
	a := &reaction.Attempt{RunID: bson.NewObjectID(), Model: "claude-sonnet-5-6"}
	a.Session = model.ClaudeReviewer(a.RunID)

	var no *reaction.Refusal
	require.ErrorAs(t, h.Start(ctx, rec, a), &no, "a runner from before this would do something else with it")
	assert.Contains(t, no.Why, "update its runner")

	off := utc.Now().Add(-time.Hour) // it waits for the machine as long as an attempt may take
	d.machines[2].LastSeenAt, d.machines[2].Status.Pipelines = &off, []string{model.SessionPipeline, model.ClaudeCommits}
	require.NoError(t, h.Start(ctx, rec, a))
	require.NoError(t, h.Start(ctx, rec, a), "a repeat finds its run")
	r := st.run
	require.NotNil(t, r)
	assert.Nil(t, old.run)
	assert.Equal(t, 1, plan.taken)
	assert.Equal(t, "bob", r.OwnerID)
	assert.Equal(t, a.RunID, r.ID)
	assert.Equal(t, model.SessionPipeline, r.Pipeline)
	assert.Equal(t, d.machines[2].ID, *r.PinnedRunnerID)
	assert.Equal(t, "claude-sonnet-5-6", r.CommitReview.Model)
	assert.Equal(t, a.Session, r.ReviewerID())
	assert.NotContains(t, a.Session, "codex", "its verdict is none of Codex")
	assert.Contains(t, r.FirstMessage(false), model.ReviewPromptFile)
	assert.False(t, r.TakesGoal())

	picked, err := s.Picked(ctx, in.Task, r.ID)
	require.NoError(t, err)
	assert.True(t, picked)
	picked, err = s.Picked(ctx, &taskmodel.Task{ID: bson.NewObjectID(), TenantID: "alice"}, r.ID)
	require.NoError(t, err)
	assert.False(t, picked, "a review of another task")
	picked, err = s.PickedCodex(ctx, in.Task, r.ID)
	require.NoError(t, err)
	assert.False(t, picked, "a Claude review is none of Codex")
	model1 := r.CommitReview.Model
	r.CommitReview.Model = ""
	picked, err = s.PickedCodex(ctx, in.Task, r.ID)
	require.NoError(t, err)
	assert.False(t, picked, "a run that reviews no report")
	r.CommitReview.Report = bson.NewObjectID()
	picked, err = s.PickedCodex(ctx, in.Task, r.ID)
	require.NoError(t, err)
	assert.True(t, picked, "a Codex review that iamhero started")
	r.CommitReview.Model, r.CommitReview.Report = model1, bson.NilObjectID

	rec.Review = tasktier.ReviewSecurity
	require.NoError(t, h.Start(ctx, rec, &reaction.Attempt{RunID: bson.NewObjectID(), Model: "claude-sonnet-5-6"}))
	assert.Equal(t, model.ReviewPipeline, old.run.Pipeline, "it looks for something else")
}

// The model comes from who did the work, and nothing is picked before a machine can run it.
func TestCommitReviews_ReadyClaude(t *testing.T) {
	s, d, st, _, in := commitSetup(t)
	ctx := tenant.Set(t.Context(), "alice")
	d.worked = []bson.ObjectID{in.Task.ID}
	by, err := s.ByCodex(ctx, in.Task)
	require.NoError(t, err)
	assert.True(t, by)

	ready := func(want string) {
		t.Helper()
		got, rerr := s.ReadyClaude(ctx, in.Task, reviewedSHA)
		require.ErrorContains(t, rerr, want)
		assert.Empty(t, got)
	}
	ready("no computer of yours hosts Claude reviews")
	seen := s.Now()
	d.machines[2].LastSeenAt, d.machines[2].Status.Pipelines = &seen, []string{model.SessionPipeline, model.ClaudeCommits}
	ready("cannot tell which models did the work")
	s.Claude = func(context.Context, *taskmodel.Task, string) (string, error) { return "", reaction.ErrPickUnknown }
	ready("does not know which models did the work")
	s.Claude = func(_ context.Context, _ *taskmodel.Task, sha string) (string, error) {
		assert.Equal(t, reviewedSHA, sha)
		return "claude-fable-5-2", nil
	}
	got, err := s.ReadyClaude(ctx, in.Task, reviewedSHA)
	require.NoError(t, err)
	assert.Equal(t, "claude-fable-5-2", got)

	in.Model, in.Brief = got, "measure S3"
	require.NoError(t, s.Start(ctx, in))
	assert.Equal(t, "measure S3", st.run.CommitReview.Brief)
	assert.Equal(t, model.SessionPipeline, st.run.Pipeline)

	for range 2 {
		st.before = append(st.before, &model.Run{ID: bson.NewObjectID(), TaskID: in.Task.ID, State: model.RunFailed, CommitReview: &model.CommitReview{SHA: reviewedSHA}})
	}
	ready("give the session_id of an open Claude session")
}
