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
	"iamhero.dev/pkg/tenant"
)

// added records a run of the project and returns it.
func (r *handRig) added(store *storage.Mongo, role model.Role, at time.Time) *model.Run {
	r.t.Helper()
	run := &model.Run{ProjectID: r.project, RunID: bson.NewObjectID(), Role: role, At: at, Through: at}
	require.NoError(r.t, store.AddRun(r.ctx, run))
	return run
}

func (r *handRig) ended(store *storage.Mongo, run *model.Run, state string) bool {
	r.t.Helper()
	end := *run
	end.EndedAt, end.To, end.State, end.USD = run.At.Add(time.Minute), 7, state, 0.5
	ok, err := store.EndTick(r.ctx, &end)
	require.NoError(r.t, err)
	return ok
}

func runIDs(runs []model.Run) []bson.ObjectID {
	out := []bson.ObjectID{}
	for i := range runs {
		out = append(out, runs[i].RunID)
	}
	return out
}

func TestEndTick_EndsOnce(t *testing.T) {
	r := newHand(t)
	store := storage.New(r.ses)
	run := r.added(store, model.RoleOrchestrator, r.now)
	assert.True(t, r.ended(store, run, "first"))
	assert.False(t, r.ended(store, run, "second"))
	got, err := store.LastState(r.ctx, r.project, time.Time{})
	require.NoError(t, err)
	assert.Equal(t, "first", got.State)
	assert.EqualValues(t, 7, got.To)
	assert.InDelta(t, 0.5, got.USD, 1e-9)
	assert.False(t, got.EndedAt.IsZero())
	assert.False(t, r.ended(store, &model.Run{RunID: bson.NewObjectID()}, "none"), "an unknown run")
}

func TestTickCost(t *testing.T) {
	r := newHand(t)
	store := storage.New(r.ses)
	run := &model.Run{ProjectID: r.project, RunID: bson.NewObjectID(), Role: model.RoleOrchestrator, At: r.now, FromUSD: 1.25}
	require.NoError(t, store.AddRun(r.ctx, run))
	for id, want := range map[bson.ObjectID]float64{run.RunID: 1.25, bson.NewObjectID(): 0} {
		got, err := store.TickCost(r.ctx, id)
		require.NoError(t, err)
		assert.InDelta(t, want, got, 1e-9)
	}
}

func TestLastState_TheNewestOwnTickSinceThatLeftOne(t *testing.T) {
	r := newHand(t)
	store := storage.New(r.ses)
	hour := func(n int) time.Time { return r.now.Add(time.Duration(n-10) * time.Hour) }
	r.ended(store, r.added(store, model.RoleOrchestrator, hour(1)), "old")
	r.ended(store, r.added(store, model.RoleOrchestrator, hour(2)), "newest")
	r.ended(store, r.added(store, model.RoleOrchestrator, hour(3)), "")
	r.ended(store, r.added(store, model.RoleExecutor, hour(4)), "of an executor")

	got, err := store.LastState(r.ctx, r.project, hour(1))
	require.NoError(t, err)
	assert.Equal(t, "newest", got.State)
	got, err = store.LastState(r.ctx, r.project, hour(3))
	require.NoError(t, err)
	assert.Nil(t, got, "nothing was left since then")
}

func TestOwnRuns_FromBeforeLimit(t *testing.T) {
	r := newHand(t)
	store := storage.New(r.ses)
	hour := func(n int) time.Time { return r.now.Add(time.Duration(n-10) * time.Hour).Truncate(time.Millisecond) }
	r.added(store, model.RoleOrchestrator, hour(1))
	second := r.added(store, model.RoleOrchestrator, hour(2))
	third := r.added(store, model.RoleOrchestrator, hour(3))
	r.added(store, model.RoleExecutor, hour(3))
	r.added(store, model.RoleOrchestrator, hour(4))

	got, err := store.OwnRuns(r.ctx, r.project, hour(2), hour(4), 10)
	require.NoError(t, err)
	assert.Equal(t, []bson.ObjectID{third.RunID, second.RunID}, runIDs(got), "from is in, before is out, the newest first")
	got, err = store.OwnRuns(r.ctx, r.project, hour(2), hour(4), 1)
	require.NoError(t, err)
	assert.Equal(t, []bson.ObjectID{third.RunID}, runIDs(got))
}

func TestDropRunAndProjectOf(t *testing.T) {
	r := newHand(t)
	store := storage.New(r.ses)
	run := r.added(store, model.RoleExecutor, r.now)
	other := tenant.Set(r.ctx, r.tenant+"-bob")
	require.NoError(t, store.DropRun(other, run.RunID))
	_, ok, err := store.ProjectOf(other, run.RunID)
	require.NoError(t, err)
	assert.False(t, ok, "another tenant")

	project, ok, err := store.ProjectOf(r.ctx, run.RunID)
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, r.project, project)

	require.NoError(t, store.DropRun(r.ctx, run.RunID))
	_, ok, err = store.ProjectOf(r.ctx, run.RunID)
	require.NoError(t, err)
	assert.False(t, ok)
}

func TestSlots_OfLiveRunsWithThePrefix(t *testing.T) {
	r := newHand(t)
	for _, run := range []bson.M{
		{"tenantID": r.tenant, "live": true, "slot": "executor-a.b-0"},
		{"tenantID": r.tenant, "live": false, "slot": "executor-a.b-1"},
		{"tenantID": r.tenant, "live": true, "slot": "executor-axb-2"}, // the prefix is no pattern
		{"tenantID": r.tenant, "live": true, "slot": "orchestrator-executor-a.b-3"},
		{"tenantID": r.tenant, "live": true},
		{"tenantID": r.tenant + "-bob", "live": true, "slot": "executor-a.b-4"},
	} {
		run["taskID"] = bson.NewObjectID() // one live run for each task, whatever the tenant
		r.insert("agent_runs", run)
	}
	got, err := storage.NewFacts(r.ses).Slots(r.ctx, "executor-a.b-")
	require.NoError(t, err)
	assert.Equal(t, []string{"executor-a.b-0"}, got)
}

func TestSetReplaced_TheFirstReasonStays(t *testing.T) {
	r := newHand(t)
	store := storage.New(r.ses)
	run := r.added(store, model.RoleOrchestrator, r.now)
	require.NoError(t, store.SetReplaced(tenant.Set(r.ctx, r.tenant+"-bob"), run.RunID, "of another tenant"))
	require.NoError(t, store.SetReplaced(r.ctx, run.RunID, "it is a day old"))
	require.NoError(t, store.SetReplaced(r.ctx, run.RunID, "a later reason"))
	got, err := store.LastRun(r.ctx, r.project, model.RoleOrchestrator)
	require.NoError(t, err)
	assert.Equal(t, "it is a day old", got.Replaced)
}
