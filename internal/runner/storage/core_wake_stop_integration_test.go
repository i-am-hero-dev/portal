//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// The time limit and the Stop button at the same moment: what a person stopped never
// counts as timed out, whichever is written first.
func TestStopLive_AStopByAPersonAtTheTimeLimit(t *testing.T) {
	runs := storage.NewRunStorage(dockermongo.PackageDatabase(t))
	owner := "tenant-" + bson.NewObjectID().Hex()
	ctx := tenant.Set(t.Context(), owner)
	require.NoError(t, runs.EnsureIndexes(ctx))
	now := utc.Now().Truncate(time.Millisecond)
	stored := func(state, slot string) *model.Run {
		r := orchestratorRun(owner, state)
		r.Slot = slot
		require.NoError(t, runs.Create(ctx, r))
		return r
	}
	stop := func(r *model.Run, at time.Time) bool {
		ok, err := runs.StopLive(ctx, owner, r.ID, at)
		require.NoError(t, err)
		return ok
	}
	overdue := func(seen *model.Run) bool {
		ok, err := runs.StopOverdue(ctx, seen, now)
		require.NoError(t, err)
		return ok
	}
	get := func(r *model.Run) *model.Run {
		got, err := runs.Get(ctx, owner, r.ID)
		require.NoError(t, err)
		return got
	}

	ended := stored(model.RunExited, "one")
	assert.False(t, stop(ended, now), "its agent has ended: there is nothing to stop")
	assert.False(t, get(ended).CancelRequested)

	first := stored(model.RunRunning, "two")
	require.True(t, stop(first, now))
	assert.False(t, overdue(first), "read before the stop, written after it")
	require.True(t, stop(first, now.Add(time.Minute)))
	got := get(first)
	assert.True(t, got.CancelRequested)
	assert.False(t, got.FailedByTime())
	require.NotNil(t, got.Orchestrator.OverdueAt, "its computer has 5 minutes all the same")
	assert.WithinDuration(t, now, *got.Orchestrator.OverdueAt, time.Millisecond, "a second Stop gives it no more time")

	late := stored(model.RunRunning, "three")
	require.True(t, overdue(late))
	assert.True(t, get(late).FailedByTime())
	require.True(t, stop(late, now.Add(time.Minute)))
	got = get(late)
	assert.False(t, got.FailedByTime(), "a person stopped it")
	assert.WithinDuration(t, now, *got.Orchestrator.OverdueAt, time.Millisecond)
}
