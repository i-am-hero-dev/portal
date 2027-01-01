//go:build integration

package storage_test

import (
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/orchestrator/storage"
	runnermodel "iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
)

func TestWake_LooksAgainWhenAnAssignmentRunsOut(t *testing.T) {
	r := newHand(t)
	ends := r.now.Add(10 * time.Minute).Truncate(time.Millisecond)
	r.put("DEMO-2", taskmodel.StatusTodo, "", func(k *taskmodel.Task) {
		k.Assignment = &taskmodel.Assignment{SessionID: "s1", ExpiresAt: ends}
	})
	due, err := r.events.NextDue(r.ctx, r.project, r.now)
	require.NoError(t, err)
	assert.WithinDuration(t, ends, due, time.Millisecond)
	got := r.coreSee(coreQuery{since: r.now, until: ends.Add(time.Minute)})
	assert.Contains(t, got, "untaken DEMO-2 s1")
}

func TestWake_LooksAgainWhenAReaderGivesNoAnswer(t *testing.T) {
	r := newHand(t)
	ends := r.now.Add(10 * time.Minute).Truncate(time.Millisecond)
	r.put("DEMO-2", taskmodel.StatusTodo, "", func(k *taskmodel.Task) { k.Reading = &taskmodel.Reading{ExpiresAt: ends} })
	due, err := r.events.NextDue(r.ctx, r.project, r.now)
	require.NoError(t, err)
	assert.WithinDuration(t, ends, due, time.Millisecond)
}

// Told twice that a run is over, it is one event; a run nobody recorded is none.
func TestWake_ARunItStartedIsOver(t *testing.T) {
	r := newHand(t)
	store := storage.New(r.ses)
	id := bson.NewObjectID()
	require.NoError(t, store.AddRun(r.ctx, &model.Run{ProjectID: r.project, RunID: id, Role: model.RoleExecutor, TaskKey: "DEMO-2", At: r.now}))
	for i := range 2 {
		project, ours, err := store.EndRun(r.ctx, id, r.now.Add(time.Duration(i)*time.Second))
		require.NoError(t, err)
		require.True(t, ours)
		require.Equal(t, r.project, project)
	}
	_, ours, err := store.EndRun(r.ctx, bson.NewObjectID(), r.now)
	require.NoError(t, err)
	assert.False(t, ours)
	got := r.coreSee(coreQuery{since: r.now.Add(-time.Minute), until: r.now.Add(time.Minute)})
	assert.Equal(t, []string{"run-over DEMO-2"}, got)
}

// An idle task that nobody works on stands still.
func TestStuck_AnIdleTask(t *testing.T) {
	r := newHand(t)
	r.put("DEMO-2", taskmodel.StatusInProgress, "", nil)
	found, err := r.events.Stuck(r.ctx, &orchestrator.StuckQuery{ProjectID: r.project, ProjectKey: "DEMO", At: r.now})
	require.NoError(t, err)
	require.Len(t, found, 1)
	assert.Equal(t, "DEMO-2", found[0].TaskKey)
}

func TestLive_AnAgentThatEnded(t *testing.T) {
	r := newHand(t)
	id := bson.NewObjectID()
	r.insert("agent_runs", bson.M{"_id": id, "tenantID": r.tenant, "taskID": bson.NewObjectID(), "state": runnermodel.RunExited, "cancelRequested": true})
	l, err := storage.NewFacts(r.ses).Live(r.ctx, id)
	require.NoError(t, err)
	assert.True(t, l.Ended)
	assert.True(t, l.Stopping)
}

func TestActive_OnlyOnAndNotPaused(t *testing.T) {
	r := newHand(t)
	on, paused, off := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	for id, doc := range map[bson.ObjectID]bson.M{on: {"on": true}, paused: {"on": true, "paused": true}, off: {"on": false}} {
		doc["tenantID"], doc["projectID"] = r.tenant, id
		r.insert("orchestrator_settings", doc)
	}
	all, err := storage.New(r.ses).Active(r.ctx, "") // of every tenant: those of other tests are left out
	require.NoError(t, err)
	got := slices.DeleteFunc(all, func(s model.Settings) bool { return s.TenantID != r.tenant })
	require.Len(t, got, 1)
	assert.Equal(t, on, got[0].ProjectID)
}

// The project was on before iamhero kept since when: a pause takes the time of the last
// change, so that what happened after it is not forgotten.
func TestSetPaused_OnBeforeTheTimeWasKept(t *testing.T) {
	r := newHand(t)
	hour := r.now.Add(-time.Hour).Truncate(time.Millisecond)
	r.insert("orchestrator_settings", bson.M{"tenantID": r.tenant, "projectID": r.project, "on": true, "updatedAt": hour})
	store := storage.New(r.ses)
	for _, paused := range []bool{true, false} {
		set, err := store.Get(r.ctx, r.project)
		require.NoError(t, err)
		require.NoError(t, store.SetPaused(r.ctx, set, paused, nil))
	}
	set, err := store.Get(r.ctx, r.project)
	require.NoError(t, err)
	assert.WithinDuration(t, hour, set.OnAt, time.Millisecond)

	set.OnAt = time.Time{}
	require.NoError(t, store.Save(r.ctx, set, &orchestrator.Saving{}))
	set, err = store.Get(r.ctx, r.project)
	require.NoError(t, err)
	assert.WithinDuration(t, hour, set.OnAt, time.Millisecond, "a save without a time keeps it")
}
