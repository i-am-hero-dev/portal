//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

func TestRunStorage_LoginLimit(t *testing.T) {
	runs := storage.NewRunStorage(dockermongo.OwnDatabase(t))
	require.NoError(t, runs.EnsureIndexes(context.Background()))
	ctx, now, machine := tenant.Set(context.Background(), "alice"), utc.Now(), bson.NewObjectID()
	claude := model.Login{RunnerID: machine}
	limited := func(l model.Login, at time.Time) bool {
		t.Helper()
		r, err := runs.LoginLimit(ctx, l, at)
		require.NoError(t, err)
		return r != nil
	}
	add := func(state string, w model.LimitWait) *model.Run {
		t.Helper()
		r := &model.Run{ID: bson.NewObjectID(), TaskID: bson.NewObjectID(), TenantID: "alice", Mode: model.ModeAuto, State: state, RunnerID: &machine, Limit: &w, CreatedAt: now, UpdatedAt: now}
		require.NoError(t, runs.Create(ctx, r))
		return r
	}
	require.False(t, limited(claude, now))

	far := now.Add(6 * 24 * time.Hour)
	r := add(model.RunRunning, model.LimitWait{At: now.Add(-time.Minute), Until: far})
	require.True(t, limited(claude, now))
	require.False(t, limited(model.Login{RunnerID: machine, Codex: true}, now), "another login of the computer")
	require.False(t, limited(model.Login{RunnerID: bson.NewObjectID()}, now), "another computer")
	project := bson.NewObjectID()
	require.False(t, limited(model.Login{RunnerID: machine, EndpointOf: &project}, now))
	waits, err := runs.LimitWaits(ctx)
	require.NoError(t, err)
	require.Len(t, waits, 1)
	require.Equal(t, r.ID, waits[0].ID)

	require.NoError(t, runs.Set(ctx, "alice", r.ID, bson.D{{Key: model.LimitEndedAtField, Value: now}}))
	assert.False(t, limited(claude, now), "the agent went on")
	require.NoError(t, runs.Set(ctx, "alice", r.ID, bson.D{{Key: model.LimitEndedAtField, Value: nil}, {Key: "cancelRequested", Value: true}}))
	assert.False(t, limited(claude, now), "a person stopped it")
	waits, err = runs.LimitWaits(ctx)
	require.NoError(t, err)
	assert.Empty(t, waits)

	// A run that ended keeps others away until the reset, however long that takes.
	require.NoError(t, runs.Set(ctx, "alice", r.ID, bson.D{{Key: "cancelRequested", Value: false}, {Key: "state", Value: model.RunCleaned}, {Key: "live", Value: false}}))
	for after, want := range map[time.Duration]bool{0: true, 5 * 24 * time.Hour: true, 6*24*time.Hour + time.Second: false} {
		assert.Equal(t, want, limited(claude, now.Add(after)), after)
	}
	// The owner changed the plan: a run that began later and ended well opens the login.
	require.NoError(t, runs.EndLoginLimit(ctx, "alice", claude, now.Add(-time.Hour), now))
	assert.True(t, limited(claude, now), "a run from before the limit proves nothing")
	require.NoError(t, runs.EndLoginLimit(ctx, "alice", claude, now.Add(time.Second), now))
	assert.False(t, limited(claude, now))

	// Of several limits the latest reset counts.
	soon := add(model.RunRunning, model.LimitWait{At: now, Until: now.Add(time.Hour)})
	later := add(model.RunRunning, model.LimitWait{At: now, Until: now.Add(2 * time.Hour)})
	by, err := runs.LoginLimit(ctx, claude, now)
	require.NoError(t, err)
	require.Equal(t, later.ID, by.ID)
	assert.NotEqual(t, soon.ID, by.ID)
}

// A run that a lease request holds back is not offered to it again.
func TestRunStorage_OldestQueued_Skips(t *testing.T) {
	runs := storage.NewRunStorage(dockermongo.OwnDatabase(t))
	ctx, now := tenant.Set(context.Background(), "alice"), utc.Now()
	var queued []bson.ObjectID
	for i := range 2 {
		r := &model.Run{ID: bson.NewObjectID(), TaskID: bson.NewObjectID(), TenantID: "alice", Mode: model.ModeAuto, Pipeline: model.DefaultPipeline, State: model.RunQueued, CreatedAt: now.Add(time.Duration(i) * time.Second)}
		require.NoError(t, runs.Create(ctx, r))
		queued = append(queued, r.ID)
	}
	next := func(skip ...bson.ObjectID) (*model.Run, error) {
		return runs.OldestQueued(ctx, "alice", "alice", bson.NewObjectID(), nil, []string{model.DefaultPipeline}, true, true, skip...)
	}
	got, err := next()
	require.NoError(t, err)
	assert.Equal(t, queued[0], got.ID)
	got, err = next(queued[0])
	require.NoError(t, err)
	assert.Equal(t, queued[1], got.ID)
	_, err = next(queued...)
	require.ErrorIs(t, err, runner.ErrRunNotFound)
}
