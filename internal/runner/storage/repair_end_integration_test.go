//go:build integration

package storage_test

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/storage"
)

func ended(t *testing.T, runs *storage.RunStorage, tenantID string, id, machine bson.ObjectID, epoch int64, result string) bool {
	t.Helper()
	ok, err := runs.EndRepair(t.Context(), tenantID, id, machine, epoch, result, "why "+result, repairNoon.Add(time.Minute))
	require.NoError(t, err)
	return ok
}

// The refusal and a failure of one lease meet: one result is stored, for good.
func TestEndRepair_OneResultOfTwo(t *testing.T) {
	runs, r, machine := repairRuns(t), repairRun(), bson.NewObjectID()
	epoch := leased(t, runs, r, machine)
	results := []string{model.RepairRefused, model.RepairFailed}
	won, errs := make([]bool, 2), make([]error, 2)
	var wg sync.WaitGroup
	for i, result := range results {
		wg.Go(func() {
			won[i], errs[i] = runs.EndRepair(t.Context(), "alice", r.ID, machine, epoch, result, "why "+result, repairNoon.Add(time.Second))
		})
	}
	wg.Wait()
	require.NoError(t, errs[0])
	require.NoError(t, errs[1])
	require.NotEqual(t, won[0], won[1])
	stored := results[0]
	if won[1] {
		stored = results[1]
	}
	before := storedRun(t, runs, r.ID)
	assert.True(t, before.RepairEndedBy(machine, epoch, stored))
	assert.Equal(t, model.RunFailed, before.State)
	assert.False(t, before.Live)
	assert.Equal(t, "why "+stored, before.Reason)
	assert.True(t, repairNoon.Add(time.Second).Equal(before.UpdatedAt))
	for _, again := range results {
		assert.False(t, ended(t, runs, "alice", r.ID, machine, epoch, again))
	}
	assert.Equal(t, before, storedRun(t, runs, r.ID), "written once")
}

func TestEndRepair_AStaleLeaseChangesNothing(t *testing.T) {
	runs, r, machine := repairRuns(t), repairRun(), bson.NewObjectID()
	old := leased(t, runs, r, machine)
	require.True(t, requeued(t, runs, r.ID, machine, old))
	epoch := leasedAgain(t, runs, r.ID, machine)
	before := storedRun(t, runs, r.ID)
	assert.False(t, ended(t, runs, "alice", r.ID, machine, old, model.RepairFailed))
	assert.False(t, ended(t, runs, "alice", r.ID, bson.NewObjectID(), epoch, model.RepairFailed), "another machine")
	assert.False(t, ended(t, runs, "bob", r.ID, machine, epoch, model.RepairFailed), "another tenant")
	assert.Equal(t, before, storedRun(t, runs, r.ID))
	assert.True(t, ended(t, runs, "alice", r.ID, machine, epoch, model.RepairFailed))
}

// A stop asked first ends the run on its own path, a run whose agent works is no refusal,
// and an ordinary run has no result.
func TestEndRepair_OnlyARepairThatPrepares(t *testing.T) {
	runs, machine := repairRuns(t), bson.NewObjectID()
	stopped := repairRun()
	epoch := leased(t, runs, stopped, machine)
	cancelAsked(t, runs, stopped.ID)
	assert.False(t, ended(t, runs, "alice", stopped.ID, machine, epoch, model.RepairFailed))
	assert.Empty(t, storedRun(t, runs, stopped.ID).Repair.Result)

	working := repairRun()
	epoch = leased(t, runs, working, machine)
	require.NoError(t, runs.Set(t.Context(), "alice", working.ID, bson.D{{Key: "state", Value: model.RunRunning}}))
	assert.False(t, ended(t, runs, "alice", working.ID, machine, epoch, model.RepairFailed), "its agent works")
	assert.Equal(t, model.RunRunning, storedRun(t, runs, working.ID).State)

	plain := repairRun()
	plain.Pipeline, plain.Repair = "", nil
	epoch = leased(t, runs, plain, machine)
	assert.False(t, ended(t, runs, "alice", plain.ID, machine, epoch, model.RepairFailed))
	assert.Equal(t, model.RunPreparing, storedRun(t, runs, plain.ID).State)
}
