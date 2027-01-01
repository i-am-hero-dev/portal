//go:build integration

package storage_test

import (
	"context"
	"sync"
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

func orchestratorRuns(t *testing.T) (context.Context, *storage.RunStorage, string) {
	owner := "tenant-" + bson.NewObjectID().Hex()
	ctx := tenant.Set(context.Background(), owner)
	runs := storage.NewRunStorage(dockermongo.PackageDatabase(t))
	require.NoError(t, runs.EnsureIndexes(ctx))
	return ctx, runs, owner
}

// Of starts of the same moment one gets the place, whatever their tasks, until
// the live run of the place ends.
func TestCreate_OneLiveRunPerSlot(t *testing.T) {
	ctx, runs, owner := orchestratorRuns(t)
	var wg sync.WaitGroup
	made := make([]*model.Run, 6)
	errs := make([]error, len(made))
	for i := range made {
		made[i] = orchestratorRun(owner, model.RunQueued)
		wg.Go(func() { errs[i] = runs.Create(ctx, made[i]) })
	}
	wg.Wait()
	var won []bson.ObjectID
	for i, err := range errs {
		if err == nil {
			won = append(won, made[i].ID)
			continue
		}
		require.ErrorIs(t, err, runner.ErrSlotTaken)
	}
	require.Len(t, won, 1)
	ok, err := runs.SetIfLive(ctx, owner, won[0], bson.D{{Key: "state", Value: model.RunCleaned}})
	require.NoError(t, err)
	require.True(t, ok)
	require.NoError(t, runs.Create(ctx, orchestratorRun(owner, model.RunQueued)))
}

// A runner that knows no orchestrators would give the run every tool.
func TestOldestQueued_OnlyARunnerThatOrchestratesGetsSuchARun(t *testing.T) {
	ctx, runs, owner := orchestratorRuns(t)
	r := orchestratorRun(owner, model.RunQueued)
	require.NoError(t, runs.Create(ctx, r))
	machine, pipelines := bson.NewObjectID(), []string{model.SessionPipeline}
	_, err := runs.OldestQueued(ctx, owner, "alice", machine, []string{model.ModeAuto}, pipelines, false, false)
	require.ErrorIs(t, err, runner.ErrRunNotFound)
	got, err := runs.OldestQueued(ctx, owner, "alice", machine, []string{model.ModeAuto}, pipelines, false, true)
	require.NoError(t, err)
	assert.Equal(t, r.ID, got.ID)
}

// The run of an orchestrator has the goal as its task, but is no run of it: it is
// neither listed there nor stopped or counted with it.
func TestOrchestratorRun_IsNoRunOfItsGoal(t *testing.T) {
	s := newOrchestration(t)
	s.set(bson.D{{Key: "hosted", Value: bson.M{"costUSD": 1.5, "costAt": utc.Now()}}})
	r := s.get()
	list, err := s.runs.ListByTask(s.ctx, r.TaskID, 5)
	require.NoError(t, err)
	assert.Empty(t, list)
	stopped, err := s.runs.StopHostedTask(s.ctx, s.tenant, r.TaskID)
	require.NoError(t, err)
	assert.Nil(t, stopped)
	costs, err := s.runs.CostRuns(s.ctx, []bson.ObjectID{r.TaskID})
	require.NoError(t, err)
	assert.Empty(t, costs, "nobody becomes an author of the goal")
	changed, err := s.runs.CostChanged(s.ctx, time.Time{}, time.Time{})
	require.NoError(t, err)
	assert.Empty(t, changed)
	due, err := s.runs.HostedStopDue(s.ctx, r)
	require.NoError(t, err)
	assert.False(t, due)
	goal, err := s.runs.GoalRun(s.ctx, s.tenant, r.TaskID)
	require.NoError(t, err)
	assert.Nil(t, goal)
}
