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
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// logged stores a run with a log that started ago.
func (r *handRig) logged(store *storage.Mongo, id bson.ObjectID, at time.Time, role model.Role, l *model.Log) bson.ObjectID {
	r.t.Helper()
	require.NoError(r.t, store.AddRun(r.ctx, &model.Run{ProjectID: r.project, RunID: id, Role: role, TaskKey: "DEMO-1", At: at, Log: l}))
	return id
}

func TestLoggedRuns_Pages(t *testing.T) {
	r := newHand(t)
	store, now := storage.New(r.ses), utc.Now().Truncate(time.Millisecond)
	const size = 10
	for i := range size {
		r.logged(store, bson.NewObjectID(), now.Add(-time.Duration(i)*time.Minute), model.RoleOrchestrator, model.NewLog(nil))
	}
	r.logged(store, bson.NewObjectID(), now.Add(-30*time.Second), model.RoleExecutor, nil)
	old := r.logged(store, bson.NewObjectID(), now.Add(-time.Hour), model.RoleOrchestrator, nil)
	page, err := store.LoggedRuns(r.ctx, r.project, time.Time{}, orchestrator.RunCursor{}, size+1)
	require.NoError(t, err)
	require.Len(t, page, size+1)
	page, err = store.LoggedRuns(r.ctx, r.project, time.Time{}, orchestrator.AfterRun(&page[size-1]), size+1)
	require.NoError(t, err)
	require.Len(t, page, 1)
	assert.Equal(t, old, page[0].RunID)
	assert.Nil(t, page[0].Log)
}

// Runs that start in the same millisecond are on one page each, whatever the
// order they were stored in.
func TestLoggedRuns_PagesOfRunsOfOneMoment(t *testing.T) {
	r := newHand(t)
	store, now := storage.New(r.ses), utc.Now().Truncate(time.Millisecond)
	want := map[bson.ObjectID]int{}
	for i, id := range []bson.ObjectID{{2}, {5}, {1}, {4}, {3}} {
		at := now
		if i > 2 {
			at = now.Add(-time.Minute)
		}
		want[r.logged(store, id, at, model.RoleOrchestrator, model.NewLog(nil))] = 1
	}
	got := map[bson.ObjectID]int{}
	var from orchestrator.RunCursor
	for range len(want) {
		page, err := store.LoggedRuns(r.ctx, r.project, now.Add(-time.Hour), from, 1)
		require.NoError(t, err)
		require.Len(t, page, 1)
		got[page[0].RunID]++
		read, ok := orchestrator.ParseRunCursor(orchestrator.AfterRun(&page[0]).String())
		require.True(t, ok)
		from = read
	}
	assert.Equal(t, want, got)
	page, err := store.LoggedRuns(r.ctx, r.project, time.Time{}, orchestrator.RunCursor{At: now}, 11)
	require.NoError(t, err)
	assert.Len(t, page, 2, "a moment without a run: only what started before it")
}

// What woke a run is read for its tenant only, and a reader that is late does not
// open or change a log that was closed.
func TestLog_WhatWokeAndAClosedLog(t *testing.T) {
	r := newHand(t)
	store := storage.New(r.ses)
	woke := []model.Reason{{Kind: model.EventHeartbeat}, {Kind: model.EventNobody, TaskKey: "DEMO-2"}}
	id := r.logged(store, bson.NewObjectID(), r.now, model.RoleOrchestrator, model.NewLog(woke))
	log, err := store.RunLog(r.ctx, id)
	require.NoError(t, err)
	assert.Equal(t, woke, log.Woke)
	assert.Equal(t, 2, log.ReasonCount)
	log, err = store.RunLog(tenant.Set(r.ctx, r.tenant+"-bob"), id)
	require.NoError(t, err)
	assert.Nil(t, log, "another tenant")

	all, err := store.OpenLogs(r.ctx, 100_000) // of every tenant: those of other tests are left out
	require.NoError(t, err)
	open := slices.DeleteFunc(all, func(run orchestrator.OpenLog) bool { return run.TenantID != r.tenant })
	require.Len(t, open, 1)
	assert.Equal(t, r.tenant, open[0].TenantID)
	require.NoError(t, store.SetSteps(r.ctx, id, &model.Log{StepCount: 2, Open: false}))
	require.NoError(t, store.SetSteps(r.ctx, id, &model.Log{StepCount: 1, Open: true}), "the slow one")
	run, err := store.OwnRun(r.ctx, r.project, id)
	require.NoError(t, err)
	assert.False(t, run.Log.Open)
	assert.Equal(t, 2, run.Log.StepCount)
	all, err = store.OpenLogs(r.ctx, 100_000)
	require.NoError(t, err)
	assert.Empty(t, slices.DeleteFunc(all, func(run orchestrator.OpenLog) bool { return run.TenantID != r.tenant }))
	_, err = store.OwnRun(r.ctx, bson.NewObjectID(), id)
	require.ErrorIs(t, err, orchestrator.ErrNoRun, "of another project")
}

func TestResults_HowTheRunWent(t *testing.T) {
	m := newMoney(t)
	id := m.run(0.25, utc.Now(), false, bson.M{"ownerID": m.tenant, "state": "failed", "reason": "the time is up", "hosted": bson.M{"costUSD": 0.25, "models": bson.A{"model-one"}}})
	got, err := m.facts.Results(m.ctx, []bson.ObjectID{id, bson.NewObjectID()})
	require.NoError(t, err)
	assert.Equal(t, map[bson.ObjectID]orchestrator.Result{id: {Failed: "the time is up", USD: 0.25, Floor: true, Models: []string{"model-one"}, Mine: true}}, got)
	got, err = m.facts.Results(actor.WithOwner(m.ctx, "bob"), []bson.ObjectID{id})
	require.NoError(t, err)
	assert.False(t, got[id].Mine, "another person's computer hosted it")
}
