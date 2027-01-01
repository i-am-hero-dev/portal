package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
)

func leaseWithRounds(t *testing.T, q *model.Run, rounds RoundOf) *model.Run {
	t.Helper()
	task := &taskmodel.Task{ID: q.TaskID, Key: "DEMO-1", Status: taskmodel.StatusReview, Tags: []taskmodel.TagPair{agentTag}}
	q.ID, q.TenantID, q.TaskKey, q.State = bson.NewObjectID(), "alice", "DEMO-1", model.RunQueued
	store := newQueuedReview(t, q)
	s, err := NewRuns(RunConfig{Runs: store.store, Tasks: givenTasks(t, task), Available: availableTasks(t), Workflows: quietWorkflows(t), Log: zap.NewNop()})
	require.NoError(t, err)
	s.SetRounds(rounds)
	r, err := s.Lease(context.Background(), &model.Runner{ID: bson.NewObjectID(), TenantID: "alice"}, 0, false)
	require.NoError(t, err)
	return r
}

// The two automatic reviews and a check run get the round of their task as it is at the
// lease. Any other run gets none.
func TestLease_TheRoundOfAChecker(t *testing.T) {
	t.Parallel()
	task, record := bson.NewObjectID(), bson.NewObjectID()
	job := func(kind string) *model.ReviewJob { return &model.ReviewJob{Reaction: record, Kind: kind} }
	for name, tc := range map[string]struct {
		run   model.Run
		asked bool
		about bson.ObjectID
	}{
		"check":     {model.Run{Mode: model.ModeAuto, Pipeline: model.ReviewPipeline, Review: job("check")}, true, record},
		"security":  {model.Run{Mode: model.ModeAuto, Pipeline: model.ReviewPipeline, Review: job("security")}, true, record},
		"check@v1":  {model.Run{Mode: model.ModeAuto, Pipeline: "check@v1"}, true, bson.NilObjectID},
		"review@v1": {model.Run{Mode: model.ModeAuto, Pipeline: "review@v1"}, false, bson.NilObjectID},
		"a test":    {model.Run{Mode: model.ModeTest}, false, bson.NilObjectID},
	} {
		asked := false
		tc.run.TaskID = task
		r := leaseWithRounds(t, &tc.run, func(_ context.Context, taskID, reactionID bson.ObjectID) (int, error) {
			asked = true
			assert.Equal(t, task, taskID, name)
			assert.Equal(t, tc.about, reactionID, name)
			return 3, nil
		})
		assert.Equal(t, tc.asked, asked, name)
		want := 0
		if tc.asked {
			want = 3
		}
		assert.Equal(t, want, r.ReviewRound, name)
	}
}

// The number is only told, so a count that fails holds up no review.
func TestLease_ACountThatFails(t *testing.T) {
	t.Parallel()
	check := func() *model.Run {
		return &model.Run{TaskID: bson.NewObjectID(), Mode: model.ModeAuto, Pipeline: "check@v1"}
	}
	r := leaseWithRounds(t, check(), func(context.Context, bson.ObjectID, bson.ObjectID) (int, error) {
		return 2, errors.New("mongo is down")
	})
	assert.Zero(t, r.ReviewRound)
	assert.Zero(t, leaseWithRounds(t, check(), nil).ReviewRound, "a hub that does not count")
}
