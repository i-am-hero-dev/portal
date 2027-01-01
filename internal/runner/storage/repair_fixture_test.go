//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
)

var repairNoon = time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

// repairRuns is the run storage on a database of this test.
func repairRuns(t *testing.T) *storage.RunStorage {
	t.Helper()
	runs := storage.NewRunStorage(dockermongo.OwnDatabase(t))
	require.NoError(t, runs.EnsureIndexes(t.Context()))
	return runs
}

// repairRun is a run of alice that repairs the conflict of a pull request, not stored yet.
func repairRun() *model.Run {
	return &model.Run{
		ID: bson.NewObjectID(), TenantID: "alice", TaskID: bson.NewObjectID(), State: model.RunQueued, Mode: model.ModeAuto,
		Pipeline: model.RepairPipeline, CreatedAt: repairNoon, UpdatedAt: repairNoon,
		Repair: &model.RepairRun{Repo: "acme/shop", PR: 7, Branch: "hero/DEMO-1", Head: "h1"},
	}
}

// leased stores r and gives it to machine; it returns the epoch of the lease.
func leased(t *testing.T, runs *storage.RunStorage, r *model.Run, machine bson.ObjectID) int64 {
	t.Helper()
	require.NoError(t, runs.Create(t.Context(), r))
	return leasedAgain(t, runs, r.ID, machine)
}

func leasedAgain(t *testing.T, runs *storage.RunStorage, id, machine bson.ObjectID) int64 {
	t.Helper()
	got, err := runs.Lease(proto.WithLeaseEpoch(t.Context(), 1), "alice", id, machine, "laptop", 0, repairNoon)
	require.NoError(t, err)
	return got.LeaseEpoch
}

func requeued(t *testing.T, runs *storage.RunStorage, id, machine bson.ObjectID, epoch int64) bool {
	t.Helper()
	ok, err := runs.RequeueIfUnconfirmed(t.Context(), "alice", id, &machine, epoch, bson.D{{Key: "state", Value: model.RunQueued}})
	require.NoError(t, err)
	return ok
}

func storedRun(t *testing.T, runs *storage.RunStorage, id bson.ObjectID) *model.Run {
	t.Helper()
	r, err := runs.Get(t.Context(), "alice", id)
	require.NoError(t, err)
	return r
}

// cancelAsked marks the run as one that somebody asked to stop.
func cancelAsked(t *testing.T, runs *storage.RunStorage, id bson.ObjectID) {
	t.Helper()
	require.NoError(t, runs.Set(t.Context(), "alice", id, bson.D{{Key: "cancelRequested", Value: true}}))
}
