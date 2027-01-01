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
)

func authorized(t *testing.T, runs *storage.RunStorage, tenantID string, id, machine bson.ObjectID, epoch int64) bool {
	t.Helper()
	ok, err := runs.AuthorizeExec(t.Context(), tenantID, id, machine, epoch, repairNoon.Add(time.Second))
	require.NoError(t, err)
	return ok
}

// The start is written once more after a lost answer, and ends the chance of a requeue.
func TestAuthorizeExec_BlocksTheRequeue(t *testing.T) {
	runs, r, machine := repairRuns(t), repairRun(), bson.NewObjectID()
	epoch := leased(t, runs, r, machine)
	for range 2 {
		assert.True(t, authorized(t, runs, "alice", r.ID, machine, epoch))
	}
	assert.False(t, requeued(t, runs, r.ID, machine, epoch))
	got := storedRun(t, runs, r.ID)
	assert.Equal(t, model.RunPreparing, got.State)
	assert.Equal(t, epoch, got.LeaseEpoch)
	require.NotNil(t, got.ExecAt)
}

// The run was requeued and leased again: the earlier epoch stays refused, also for the same
// machine, and the later one starts.
func TestAuthorizeExec_OnlyTheCurrentLease(t *testing.T) {
	runs, r, machine := repairRuns(t), repairRun(), bson.NewObjectID()
	old := leased(t, runs, r, machine)
	require.True(t, requeued(t, runs, r.ID, machine, old))
	assert.False(t, authorized(t, runs, "alice", r.ID, machine, old), "nobody holds the run")
	epoch := leasedAgain(t, runs, r.ID, machine)
	require.Greater(t, epoch, old)
	assert.False(t, authorized(t, runs, "alice", r.ID, machine, old))
	assert.False(t, authorized(t, runs, "alice", r.ID, bson.NewObjectID(), epoch), "another machine")
	assert.False(t, authorized(t, runs, "bob", r.ID, machine, epoch), "another tenant")
	assert.Nil(t, storedRun(t, runs, r.ID).ExecAt, "nothing was written")
	assert.True(t, authorized(t, runs, "alice", r.ID, machine, epoch))
}

func TestAuthorizeExec_NotAfterAStopOrTheEnd(t *testing.T) {
	runs, machine := repairRuns(t), bson.NewObjectID()
	stopped := repairRun()
	epoch := leased(t, runs, stopped, machine)
	cancelAsked(t, runs, stopped.ID)
	assert.False(t, authorized(t, runs, "alice", stopped.ID, machine, epoch))

	over := repairRun()
	epoch = leased(t, runs, over, machine)
	require.NoError(t, runs.Set(t.Context(), "alice", over.ID, bson.D{{Key: "state", Value: model.RunFailed}}))
	assert.False(t, authorized(t, runs, "alice", over.ID, machine, epoch))
}
