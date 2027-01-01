//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/filltest"
	"iamhero.dev/pkg/tenant"
)

func TestRunStorage_GoalRun(t *testing.T) {
	runs := storage.NewRunStorage(dockermongo.OwnDatabase(t))
	ctx, task := tenant.Set(context.Background(), "alice"), bson.NewObjectID()
	found := func() *model.Run {
		t.Helper()
		r, err := runs.GoalRun(ctx, "alice", task)
		require.NoError(t, err)
		return r
	}
	require.Nil(t, found())
	run := &model.Run{TenantID: "alice", TaskID: task, Mode: model.ModeAuto, Pipeline: model.SessionPipeline, State: model.RunRunning, LeaseEpoch: 4, KeeperSession: true}
	require.NoError(t, runs.Create(ctx, run))
	require.NotNil(t, found(), "a session from before goals")

	set := func(on model.Run, prev, next int64, text string) bool {
		t.Helper()
		ok, err := runs.SetGoal(ctx, &on, prev, &model.SessionGoal{Version: next, Text: text, Epoch: on.LeaseEpoch})
		require.NoError(t, err)
		return ok
	}
	require.True(t, set(*run, 0, 1, "one"))
	require.False(t, set(*run, 0, 1, "late"), "another version came in between")
	older := *run
	older.LeaseEpoch = 3
	require.False(t, set(older, 1, 2, "old lease"))
	assert.Equal(t, "one", found().Goal.Text)

	// A new goal is written over the old one, and what became of earlier versions stays.
	became := &model.SessionGoal{}
	filltest.Fill(became)
	became.Version = 1
	require.NoError(t, runs.Set(ctx, "alice", run.ID, bson.D{{Key: "goal", Value: became}}))
	next := &model.SessionGoal{Version: 2, Text: "two", At: became.At.Add(time.Hour), Epoch: 4}
	ok, err := runs.SetGoal(ctx, run, 1, next)
	require.NoError(t, err)
	require.True(t, ok)
	want := *became
	want.Version, want.Text, want.At, want.Epoch = next.Version, next.Text, next.At, next.Epoch
	assert.Equal(t, &want, found().Goal)

	require.NoError(t, runs.Set(ctx, "alice", run.ID, bson.D{{Key: "taskStop", Value: true}}))
	assert.Nil(t, found(), "a stopping session gets no new goal")
	assert.False(t, set(*run, 2, 3, "stopped"))
}
