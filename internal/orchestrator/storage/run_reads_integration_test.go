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
)

// Runs are those not over, the hosts that ended since, and all that began since ticks.
func TestRuns_WhichAreRead(t *testing.T) {
	r := newHand(t)
	store := storage.New(r.ses)
	require.NoError(t, store.EnsureIndexes(r.ctx))
	ago := func(h int) time.Time { return r.now.Add(-time.Duration(h) * time.Hour).Truncate(time.Millisecond) }
	add := func(at, ended time.Time, session bson.ObjectID) bson.ObjectID {
		run := &model.Run{ProjectID: r.project, RunID: bson.NewObjectID(), Role: model.RoleExecutor, At: at, Session: session}
		require.NoError(t, store.AddRun(r.ctx, run))
		if !ended.IsZero() {
			_, _, err := store.EndRun(r.ctx, run.RunID, ended)
			require.NoError(t, err)
		}
		return run.RunID
	}
	live := add(ago(100), time.Time{}, bson.ObjectID{})
	endedSince := add(ago(90), ago(10), bson.ObjectID{})
	add(ago(80), ago(70), bson.ObjectID{})    // ended before since
	add(ago(60), ago(10), bson.NewObjectID()) // a tick that began before ticks
	recent := add(ago(1), ago(1), bson.NewObjectID())

	got, err := store.Runs(r.ctx, r.project, ago(20), ago(2))
	require.NoError(t, err)
	assert.Equal(t, []bson.ObjectID{recent, endedSince, live}, runIDs(got), "the newest first")
}

func TestLastRun_TheNewestOfTheRole(t *testing.T) {
	r := newHand(t)
	store := storage.New(r.ses)
	none, err := store.LastRun(r.ctx, r.project, model.RoleOrchestrator)
	require.NoError(t, err)
	assert.Nil(t, none)
	r.added(store, model.RoleOrchestrator, r.now.Add(-2*time.Hour))
	newest := r.added(store, model.RoleOrchestrator, r.now.Add(-time.Hour))
	r.added(store, model.RoleExecutor, r.now)
	got, err := store.LastRun(r.ctx, r.project, model.RoleOrchestrator)
	require.NoError(t, err)
	assert.Equal(t, newest.RunID, got.RunID)
}

// A run ends once, and a session that ends ends its ticks.
func TestEndRun_KeepsTheFirstEnd(t *testing.T) {
	r := newHand(t)
	store := storage.New(r.ses)
	session := bson.NewObjectID()
	tick := &model.Run{ProjectID: r.project, RunID: bson.NewObjectID(), Role: model.RoleOrchestrator, At: r.now, Session: session}
	require.NoError(t, store.AddRun(r.ctx, tick))
	first := r.now.Add(time.Minute).Truncate(time.Millisecond)
	for _, at := range []time.Time{first, first.Add(time.Hour)} {
		_, _, err := store.EndRun(r.ctx, session, at)
		require.NoError(t, err)
	}
	got, err := store.LastRun(r.ctx, r.project, model.RoleOrchestrator)
	require.NoError(t, err)
	assert.True(t, got.EndedAt.Equal(first))
}

// An own run that read nothing from the moment on is not one of those since then.
func TestOwnRuns_ReadThroughTheMoment(t *testing.T) {
	r := newHand(t)
	store := storage.New(r.ses)
	from := r.now.Add(-time.Hour)
	run := &model.Run{ProjectID: r.project, RunID: bson.NewObjectID(), Role: model.RoleOrchestrator, At: r.now, Through: from.Add(-time.Minute)}
	require.NoError(t, store.AddRun(r.ctx, run))
	got, err := store.OwnRuns(r.ctx, r.project, from, r.now.Add(time.Minute), 10)
	require.NoError(t, err)
	assert.Empty(t, got)
}
