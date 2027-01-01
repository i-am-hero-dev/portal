//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/orchestrator/storage"
	runmodel "iamhero.dev/internal/runner/model"
	runstorage "iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
)

// A repair run is registered again by every sweep after a crash. The first registration
// stands: a replay cannot turn it into a review, move it to another project or count its
// cost twice. A dropped one costs nothing, and only its own tenant drops it.
func TestAddRun_ARepairIsWorkOnce(t *testing.T) {
	ses := dockermongo.PackageDatabase(t)
	owner := "tenant-" + bson.NewObjectID().Hex()
	ctx, bob := tenant.Set(t.Context(), owner), tenant.Set(t.Context(), "tenant-"+bson.NewObjectID().Hex())
	store := storage.New(ses)
	require.NoError(t, store.EnsureIndexes(ctx))
	runs := runstorage.NewRunStorage(ses)
	require.NoError(t, runs.EnsureIndexes(ctx))

	noon := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	midnight, cost := noon.Truncate(24*time.Hour), 1.5
	run := &runmodel.Run{
		ID: bson.NewObjectID(), TenantID: owner, TaskID: bson.NewObjectID(), State: runmodel.RunPreparing, Mode: runmodel.ModeAuto, CreatedAt: noon, UpdatedAt: noon,
		Steps: []runmodel.RunStep{{Name: "agent", Status: runmodel.StepOK, StartedAt: noon, CostUSD: &cost}},
	}
	require.NoError(t, runs.Create(ctx, run))
	own := &model.Run{ProjectID: bson.NewObjectID(), RunID: run.ID, Role: model.RoleExecutor, TaskKey: "DEMO-1", TaskID: run.TaskID, At: noon}
	require.NoError(t, store.AddRun(ctx, own))
	require.NoError(t, store.AddRun(ctx, own))
	replay := *own
	replay.Role, replay.ProjectID, replay.At = model.RoleReview, bson.NewObjectID(), noon.Add(time.Hour)
	require.NoError(t, store.AddRun(ctx, &replay))

	registered := func(project bson.ObjectID) []model.Run {
		got, err := store.Runs(ctx, project, midnight, midnight)
		require.NoError(t, err)
		return got
	}
	got := registered(own.ProjectID)
	require.Len(t, got, 1)
	assert.Equal(t, model.RoleExecutor, got[0].Role)
	assert.True(t, noon.Equal(got[0].At))
	assert.Empty(t, registered(replay.ProjectID))

	day, err := storage.NewFacts(ses).Day(ctx, own.ProjectID, got, nil, midnight, noon)
	require.NoError(t, err)
	assert.InDelta(t, cost, day.Work.USD, 1e-9)
	assert.Zero(t, day.Reviews.USD)
	assert.Equal(t, []bson.ObjectID{run.ID}, day.Live)

	require.NoError(t, store.DropRun(bob, run.ID))
	assert.Len(t, registered(own.ProjectID), 1)
	require.NoError(t, store.DropRun(ctx, run.ID))
	require.NoError(t, store.DropRun(ctx, run.ID), "a second sweep drops it again")
	assert.Empty(t, registered(own.ProjectID))
}
