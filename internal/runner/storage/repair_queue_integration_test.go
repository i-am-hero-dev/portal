//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/storage"
)

func timedOut(t *testing.T, runs *storage.RunStorage, id bson.ObjectID) bool {
	t.Helper()
	ok, err := runs.SetIfQueued(t.Context(), "alice", id, bson.D{{Key: "state", Value: model.RunFailed}, {Key: "reason", Value: "too late"}})
	require.NoError(t, err)
	return ok
}

// The timeout of a queued run and the lease of a runner exclude each other.
func TestSetIfQueued_AgainstALease(t *testing.T) {
	runs, machine := repairRuns(t), bson.NewObjectID()
	late := repairRun()
	require.NoError(t, runs.Create(t.Context(), late))
	ok, err := runs.SetIfQueued(t.Context(), "bob", late.ID, bson.D{{Key: "state", Value: model.RunFailed}})
	require.NoError(t, err)
	require.False(t, ok, "another tenant")
	require.True(t, timedOut(t, runs, late.ID))
	_, err = runs.Lease(proto.WithLeaseEpoch(t.Context(), 1), "alice", late.ID, machine, "laptop", 0, repairNoon)
	require.ErrorIs(t, err, runner.ErrRunNotFound)
	got := storedRun(t, runs, late.ID)
	assert.Equal(t, model.RunFailed, got.State)
	assert.False(t, got.Live, "it is not live any more")

	taken := repairRun()
	epoch := leased(t, runs, taken, machine)
	assert.False(t, timedOut(t, runs, taken.ID))
	assert.Equal(t, model.RunPreparing, storedRun(t, runs, taken.ID).State)
	require.True(t, requeued(t, runs, taken.ID, machine, epoch))
	assert.True(t, timedOut(t, runs, taken.ID), "a requeued run that nobody takes ends too")
}

// Two callers make the run of one id: the first one stands, also when it is over already,
// so a creator that comes late leaves no live run behind.
func TestCreate_OneRunPerID(t *testing.T) {
	runs := repairRuns(t)
	first := repairRun()
	first.State = model.RunFailed
	require.NoError(t, runs.Create(t.Context(), first))
	late := repairRun()
	late.ID, late.TaskID = first.ID, first.TaskID
	require.Error(t, runs.Create(t.Context(), late))
	got := storedRun(t, runs, first.ID)
	assert.Equal(t, model.RunFailed, got.State)
	assert.False(t, got.Live)
	_, err := runs.Get(t.Context(), "bob", first.ID)
	require.ErrorIs(t, err, runner.ErrRunNotFound)
	_, err = runs.Get(t.Context(), "alice", bson.NewObjectID())
	require.ErrorIs(t, err, runner.ErrRunNotFound)
}

// What the run repairs is stored with it: the runner gets nothing else.
func TestCreate_KeepsTheRepair(t *testing.T) {
	runs, r := repairRuns(t), repairRun()
	require.NoError(t, runs.Create(t.Context(), r))
	got := storedRun(t, runs, r.ID)
	assert.True(t, got.Live)
	assert.True(t, got.IsRepair())
	assert.Equal(t, &model.RepairRun{Repo: "acme/shop", PR: 7, Branch: "hero/DEMO-1", Head: "h1"}, got.Repair)
}

// The repair run is the older one. A runner that does not list its pipeline is offered the
// ordinary run behind it.
func TestOldestQueued_ARepairOnlyForACapableRunner(t *testing.T) {
	runs, machine := repairRuns(t), bson.NewObjectID()
	repair, plain := repairRun(), repairRun()
	plain.Pipeline, plain.Repair, plain.CreatedAt = "", nil, repairNoon.Add(time.Second)
	require.NoError(t, runs.Create(t.Context(), repair))
	require.NoError(t, runs.Create(t.Context(), plain))
	for want, pipelines := range map[bson.ObjectID][]string{
		plain.ID:  {model.DefaultPipeline},
		repair.ID: {model.DefaultPipeline, model.RepairPipeline},
	} {
		got, err := runs.OldestQueued(t.Context(), "alice", "alice", machine, nil, pipelines, true, true)
		require.NoError(t, err)
		assert.Equal(t, want, got.ID, pipelines)
	}
}
