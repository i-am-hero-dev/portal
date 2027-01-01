package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

func reviewDesk(t *testing.T) (*ReviewRuns, *runDesk, *dayPlan, *reaction.Record) {
	t.Helper()
	st, plan := newRunDesk(t), newDayPlan(t)
	rec := &reaction.Record{ID: bson.NewObjectID(), TenantID: "alice", OwnerID: "bob", TaskID: bson.NewObjectID(), TaskKey: "DEMO-1", Repo: "acme/shop", SHA: "1a2b3c4d5e6f70819293a4b5c6d7e8f901234567", Review: "check"}
	return &ReviewRuns{Runs: st.store, Workflows: quietWorkflows(t), Plan: plan.mock, Log: zap.NewNop(), Now: utc.Now}, st, plan, rec
}

func TestReviewRuns_StartQueuesOneRunOfTheCommit(t *testing.T) {
	s, st, plan, rec := reviewDesk(t)
	ctx := tenant.Set(context.Background(), "alice")
	a := &reaction.Attempt{RunID: bson.NewObjectID(), Model: "claude-sonnet-5-6"}
	require.NoError(t, s.Start(ctx, rec, a))
	r := st.run
	assert.Equal(t, a.RunID, r.ID)
	assert.Equal(t, "bob", r.OwnerID, "on the machine of the person who worked on it")
	assert.Equal(t, model.ReviewPipeline, r.Pipeline)
	assert.Equal(t, []string{"acme/shop"}, r.Repos)
	assert.Equal(t, rec.SHA, r.Review.SHA)
	assert.Equal(t, "claude-sonnet-5-6", r.Review.Model)

	require.NoError(t, s.Start(ctx, rec, a), "a repeat finds its run")
	assert.Equal(t, 1, plan.taken)
}

func TestReviewRuns_StartThatCannotBe(t *testing.T) {
	ctx := tenant.Set(context.Background(), "alice")
	a := &reaction.Attempt{RunID: bson.NewObjectID()}
	s, _, plan, rec := reviewDesk(t)
	plan.refuse = errx.Forbidden("no agent runs left today")
	var no *reaction.Refusal
	require.ErrorAs(t, s.Start(ctx, rec, a), &no)
	assert.Contains(t, no.Why, "no agent runs left today")

	s, st, plan, rec := reviewDesk(t)
	st.create = runner.ErrRunLive
	require.ErrorIs(t, s.Start(ctx, rec, a), runner.ErrRunLive, "tried again later")
	assert.Equal(t, 1, plan.given, "the day's allowance is given back")
}

func TestReviewRuns_EndedAndStop(t *testing.T) {
	ctx := tenant.Set(context.Background(), "alice")
	s, st, _, _ := reviewDesk(t)
	id := bson.NewObjectID()
	why, err := s.Ended(ctx, "alice", id)
	require.NoError(t, err)
	assert.Equal(t, "its run is gone", why)
	require.NoError(t, s.Stop(ctx, "alice", id, "late"), "nothing to stop")

	st.run = &model.Run{ID: id, State: model.RunRunning}
	why, err = s.Ended(ctx, "alice", id)
	require.NoError(t, err)
	assert.Empty(t, why)
	require.NoError(t, s.Stop(ctx, "alice", id, "late"))
	assert.Equal(t, bson.E{Key: "cancelRequested", Value: true}, st.set[0], "a running one is asked to stop")

	st.run = &model.Run{ID: id, State: model.RunFailed, Reason: "no machine took it"}
	why, err = s.Ended(ctx, "alice", id)
	require.NoError(t, err)
	assert.Equal(t, "no machine took it", why)

	st.run = &model.Run{ID: id, State: model.RunQueued}
	require.NoError(t, s.Stop(ctx, "alice", id, "late"))
	assert.Equal(t, model.RunCancelled, st.run.State)
}

// Nobody picks the pipeline of a review or a conflict repair by hand: it would have no commit
// and no reservation.
func TestPipelineFor_OnlyByHubIsNotPicked(t *testing.T) {
	ctx := tenant.Set(context.Background(), "alice")
	for _, p := range []string{model.ReviewPipeline, model.RepairPipeline} {
		s, _, _ := queueEnv(t, []taskmodel.TagPair{agentTag}, fixedDefault{})
		_, err := s.pipelineFor(ctx, &taskmodel.Task{}, p)
		require.ErrorContains(t, err, "cannot be picked", p)
		_, err = s.pipelineFor(ctx, &taskmodel.Task{Tags: []taskmodel.TagPair{{Key: "pipeline", Value: p}}, TagHistory: []taskmodel.TagChange{{Key: "pipeline", Value: p, By: "you"}}}, "")
		require.ErrorContains(t, err, "cannot be picked", "the owner tagged it "+p)
		s.SetPipelineDefaults(pipelineDefault(t, p, nil))
		_, err = s.pipelineFor(ctx, &taskmodel.Task{}, "")
		require.ErrorContains(t, err, "cannot be picked", p)
	}
}
