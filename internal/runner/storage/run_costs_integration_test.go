//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// TestRunStorage_CostRuns: every run of the task comes back with its
// prices, only the task's and only the tenant's.
func TestRunStorage_CostRuns(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := container.Session("test_run_costs")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	runs := storage.NewRunStorage(ses)
	require.NoError(t, runs.EnsureIndexes(context.Background()))

	task := bson.NewObjectID()
	now := utc.Now()
	cost := 1.25
	mk := func(tenantID string, taskID bson.ObjectID, steps []model.RunStep) {
		t.Helper()
		r := &model.Run{TenantID: tenantID, TaskID: taskID, TaskKey: "DEMO-1", Mode: model.ModeAuto, State: model.RunCleaned,
			CreatedAt: now, UpdatedAt: now, Steps: steps}
		require.NoError(t, runs.Create(context.Background(), r))
	}
	mk("t", task, []model.RunStep{{Name: "agent", Try: 1, Status: model.StepOK, StartedAt: now, Result: "exit 0", CostUSD: &cost}})
	mk("t", task, nil)
	mk("t", bson.NewObjectID(), []model.RunStep{{Name: "agent", Try: 1, Status: model.StepOK, CostUSD: &cost}})
	mk("other", task, []model.RunStep{{Name: "agent", Try: 1, Status: model.StepOK, CostUSD: &cost}})

	byTask, err := runs.CostRuns(tenant.Set(context.Background(), "t"), []bson.ObjectID{task})
	require.NoError(t, err)
	got, capped := byTask[task].Runs, byTask[task].Capped
	require.Len(t, got, 2, "the task's runs, this tenant only")
	assert.False(t, capped)
	var steps []model.RunStep
	for _, r := range got {
		steps = append(steps, r.Steps...)
	}
	require.Len(t, steps, 1)
	assert.Equal(t, "agent", steps[0].Name)
	require.NotNil(t, steps[0].CostUSD)
	assert.InDelta(t, 1.25, *steps[0].CostUSD, 1e-9)
	assert.Empty(t, steps[0].Result, "only the fields a price needs are read")
	assert.InDelta(t, 1.25, model.CostOf(steps).USD, 1e-9)

	// A run that walks its epic for QA only reviews it: the price reader has to see that.
	epic := bson.NewObjectID()
	require.NoError(t, runs.Create(context.Background(), &model.Run{TenantID: "t", TaskID: epic, Mode: model.ModeAuto, State: model.RunQueued, CreatedAt: now, UpdatedAt: now,
		QA: &model.QAJob{Repo: "acme/shop", SHA: "a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1"}}))
	byTask, err = runs.CostRuns(tenant.Set(context.Background(), "t"), []bson.ObjectID{epic})
	require.NoError(t, err)
	require.Len(t, byTask[epic].Runs, 1)
	assert.True(t, byTask[epic].Runs[0].ReviewsEpic())
	assert.True(t, byTask[epic].Runs[0].IsReview())

	// Past the cap only the newest 500 runs are read, and the result says so.
	busy := bson.NewObjectID()
	for range 501 {
		mk("t", busy, []model.RunStep{{Name: "agent", Try: 1, Status: model.StepOK, CostUSD: &cost}})
	}
	byTask, err = runs.CostRuns(tenant.Set(context.Background(), "t"), []bson.ObjectID{busy, task, bson.NewObjectID()})
	require.NoError(t, err)
	assert.Len(t, byTask, 2, "a task without runs is left out")
	assert.Len(t, byTask[task].Runs, 2)
	assert.False(t, byTask[task].Capped, "another task's cap is not this one's")
	got, capped = byTask[busy].Runs, byTask[busy].Capped
	assert.Len(t, got, 500)
	assert.True(t, capped, "more runs than read: the sum is a lower bound")
}
