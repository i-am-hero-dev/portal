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

// What is not there has an answer of its own, also when another tenant has it.
func TestMongo_WhatIsMissing(t *testing.T) {
	db, ctx, tid, task := dockermongo.PackageDatabase(t), t.Context(), "tenant-"+bson.NewObjectID().Hex(), bson.NewObjectID()
	jobs, plans := testtrain.NewStore(db), testtrain.NewPlans(db)
	p, err := plans.Of(ctx, tid, task)
	require.NoError(t, err)
	assert.Equal(t, &testtrain.Plan{TaskID: task, TenantID: tid}, p, "an empty plan")

	j, err := jobs.Add(ctx, &testtrain.Job{TenantID: tid, OwnerID: "alice", TaskIDs: []bson.ObjectID{task}, Repo: "acme/shop", SHA: first, Kind: "browser", Command: "make e2e", Limit: time.Hour})
	require.NoError(t, err)
	turn, err := plans.Begin(ctx, tid, task)
	require.NoError(t, err)
	tr := testtrain.Train{ID: bson.NewObjectID(), TenantID: tid, TaskID: task, Repo: "acme/shop", SHA: first}
	require.NoError(t, plans.Commit(ctx, tid, task, turn, []testtrain.Train{tr}))
	for _, c := range []struct {
		tenant  string
		job     bson.ObjectID
		train   bson.ObjectID
		missing bool
	}{{tid, j.ID, tr.ID, false}, {tid, bson.NewObjectID(), bson.NewObjectID(), true}, {"other-" + tid, j.ID, tr.ID, true}} {
		_, jobErr := jobs.Get(ctx, c.tenant, c.job)
		_, _, trainErr := plans.Train(ctx, c.tenant, c.train)
		if c.missing {
			require.ErrorIs(t, jobErr, testtrain.ErrNoJob)
			require.ErrorIs(t, trainErr, testtrain.ErrNoTrain)
			continue
		}
		require.NoError(t, jobErr)
		require.NoError(t, trainErr)
	}
}

// A plan that was slow ends its own turn and nothing of the newer one.
func TestMongo_SettleNeverGoesBack(t *testing.T) {
	db, ctx, tid, task := dockermongo.PackageDatabase(t), t.Context(), "tenant-"+bson.NewObjectID().Hex(), bson.NewObjectID()
	plans := testtrain.NewPlans(db)
	for range 2 {
		_, err := plans.Ask(ctx, tid, task, "{}")
		require.NoError(t, err)
		_, err = plans.Begin(ctx, tid, task)
		require.NoError(t, err)
	}
	require.NoError(t, plans.Settle(ctx, tid, task, 2, 2))
	require.NoError(t, plans.Settle(ctx, tid, task, 1, 1))
	p, err := plans.Of(ctx, tid, task)
	require.NoError(t, err)
	assert.Equal(t, []int64{2, 2}, []int64{p.Done, p.Ended})
	assert.False(t, p.Pending())
}
