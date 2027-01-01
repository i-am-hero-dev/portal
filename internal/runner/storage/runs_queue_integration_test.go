//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

func runsOnOwnDatabase(t *testing.T) *storage.RunStorage {
	t.Helper()
	ses := dockermongo.DatabaseWith(t, func(ses *mg.Session) error {
		return storage.NewRunStorage(ses).EnsureIndexes(context.Background())
	})
	return storage.NewRunStorage(ses)
}

func queuedRun(at time.Time) *model.Run {
	return &model.Run{TenantID: "alice", OwnerID: "alice", TaskID: bson.NewObjectID(), Mode: model.ModeAuto, Pipeline: model.SessionPipeline, State: model.RunQueued, CreatedAt: at, UpdatedAt: at}
}

// A runner takes the oldest queued run that it is able to run.
func TestRunStorage_OldestQueuedFilters(t *testing.T) {
	runs, ctx, now := runsOnOwnDatabase(t), context.Background(), utc.Now()
	me, other := bson.NewObjectID(), bson.NewObjectID()
	pinned, dangerous, orchestrator, test, old, young := queuedRun(now.Add(-6*time.Hour)), queuedRun(now.Add(-5*time.Hour)), queuedRun(now.Add(-4*time.Hour)), queuedRun(now.Add(-3*time.Hour)), queuedRun(now.Add(-2*time.Hour)), queuedRun(now.Add(-time.Hour))
	pinned.PinnedRunnerID = &other
	dangerous.Danger = true
	orchestrator.Orchestrator = &model.OrchestratorJob{}
	test.Mode, test.Pipeline = model.ModeTest, ""
	for _, r := range []*model.Run{young, old, test, orchestrator, dangerous, pinned} {
		require.NoError(t, runs.Create(ctx, r))
	}
	take := func(modes, pipelines []string, danger, orchestrates bool, skip ...bson.ObjectID) bson.ObjectID {
		t.Helper()
		r, err := runs.OldestQueued(ctx, "alice", "alice", me, modes, pipelines, danger, orchestrates, skip...)
		require.NoError(t, err)
		return r.ID
	}
	session := []string{model.SessionPipeline}
	require.Equal(t, orchestrator.ID, take(nil, session, true, true), "the orchestrator's run is first in line")
	require.Equal(t, dangerous.ID, take(nil, session, true, true, orchestrator.ID), "the pinned one is another machine's")
	require.Equal(t, orchestrator.ID, take(nil, session, false, true))
	require.Equal(t, test.ID, take(nil, session, false, false))
	require.Equal(t, old.ID, take([]string{model.ModeAuto}, session, false, false))
	require.Equal(t, young.ID, take([]string{model.ModeAuto}, session, false, false, old.ID))
	_, err := runs.OldestQueued(ctx, "alice", "alice", me, []string{model.ModeAuto}, []string{}, false, false)
	require.ErrorIs(t, err, runner.ErrRunNotFound, "no pipeline for an agent run")
	_, err = runs.OldestQueued(ctx, "bob", "bob", me, nil, session, true, true)
	require.ErrorIs(t, err, runner.ErrRunNotFound, "another tenant")
}

// One live run holds a slot; the task's list is the tenant's, newest first.
func TestRunStorage_SlotAndListByTask(t *testing.T) {
	runs, ctx, now := runsOnOwnDatabase(t), tenant.Set(context.Background(), "alice"), utc.Now()
	one, two := queuedRun(now), queuedRun(now)
	one.Slot, two.Slot = "executor-1", "executor-1"
	require.NoError(t, runs.Create(ctx, one))
	require.ErrorIs(t, runs.Create(ctx, two), runner.ErrSlotTaken)

	task := bson.NewObjectID()
	var made []bson.ObjectID
	for i := range 3 {
		r := queuedRun(now.Add(time.Duration(i) * time.Minute))
		r.TaskID, r.State = task, model.RunFailed
		require.NoError(t, runs.Create(ctx, r))
		made = append(made, r.ID)
	}
	list, err := runs.ListByTask(ctx, task, 2)
	require.NoError(t, err)
	require.Len(t, list, 2)
	require.Equal(t, []bson.ObjectID{made[2], made[1]}, []bson.ObjectID{list[0].ID, list[1].ID})
	list, err = runs.ListByTask(tenant.Set(context.Background(), "bob"), task, 10)
	require.NoError(t, err)
	require.Empty(t, list)
	_, err = runs.Get(ctx, "bob", made[0])
	require.ErrorIs(t, err, runner.ErrRunNotFound)
}
