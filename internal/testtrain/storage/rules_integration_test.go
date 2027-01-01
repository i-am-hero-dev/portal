//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/testtrain"
	"iamhero.dev/pkg/dockertool/dockermongo"
)

// A late planner adds the job again: the task is on it once, for the newest plan.
func TestMongo_AddAgainByAnOlderPlan(t *testing.T) {
	db, ctx, tid, task := dockermongo.PackageDatabase(t), t.Context(), "tenant-"+bson.NewObjectID().Hex(), bson.NewObjectID()
	jobs := testtrain.NewStore(db)
	var ids []bson.ObjectID
	for _, gen := range []int64{5, 3} {
		j, err := jobs.Add(ctx, &testtrain.Job{TenantID: tid, OwnerID: "alice", TaskIDs: []bson.ObjectID{task}, Repo: "acme/shop", SHA: first, Kind: "browser", Command: "make e2e", Limit: time.Hour, Gen: gen})
		require.NoError(t, err)
		assert.Equal(t, []bson.ObjectID{task}, j.TaskIDs)
		ids = append(ids, j.ID)
	}
	assert.Equal(t, ids[0], ids[1])
	for _, c := range []struct {
		gen  int64
		left int
	}{{4, 1}, {5, 0}} { // a plan between the two is older than the one that wants the job
		require.NoError(t, jobs.Leave(ctx, &testtrain.Plan{TenantID: tid, TaskID: task, Gen: c.gen}))
		js, err := jobs.Of(ctx, tid, "acme/shop", first)
		require.NoError(t, err)
		assert.Len(t, js, c.left)
	}
}

func TestMongo_WhichTrainADecisionIsFor(t *testing.T) {
	db, ctx, tid, task := dockermongo.PackageDatabase(t), t.Context(), "tenant-"+bson.NewObjectID().Hex(), bson.NewObjectID()
	plans := testtrain.NewPlans(db)
	turn, err := plans.Begin(ctx, tid, task)
	require.NoError(t, err)
	tr := testtrain.Train{ID: bson.NewObjectID(), TenantID: tid, TaskID: task, Repo: "acme/shop", SHA: first, Round: 1, HandOver: bson.NewObjectID(), AskedAt: time.UnixMilli(1_700_000_000_000).UTC()}
	require.NoError(t, plans.Commit(ctx, tid, task, turn, []testtrain.Train{tr}))
	require.NoError(t, plans.Settle(ctx, tid, task, 0, turn))
	decide := func(tr testtrain.Train, n testtrain.Note) bool {
		ok, derr := plans.Decide(ctx, &tr, &n)
		require.NoError(t, derr)
		return ok
	}
	one, other := testtrain.Note{ID: bson.NewObjectID(), JobID: bson.NewObjectID()}, testtrain.Note{ID: bson.NewObjectID(), JobID: bson.NewObjectID()}
	for name, spoil := range map[string]func(tr *testtrain.Train){
		"another round":     func(tr *testtrain.Train) { tr.Round++ },
		"another time":      func(tr *testtrain.Train) { tr.AskedAt = tr.AskedAt.Add(time.Millisecond) },
		"another hand-over": func(tr *testtrain.Train) { tr.HandOver = bson.NewObjectID() },
	} {
		old := tr
		spoil(&old)
		assert.False(t, decide(old, one), name)
	}
	assert.True(t, decide(tr, one))
	assert.True(t, decide(tr, other))

	require.NoError(t, plans.Told(ctx, tid, task, other.ID))
	p, err := plans.Of(ctx, tid, task)
	require.NoError(t, err)
	other.Told = true
	assert.Equal(t, []testtrain.Note{one, other}, p.Say, "only that one is told")

	_, err = plans.Begin(ctx, tid, task)
	require.NoError(t, err)
	assert.False(t, decide(tr, one), "decided before, and the train does not count now")
}
