//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	runnerstore "iamhero.dev/internal/runner/storage"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/testtrain"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/utc"
)

// silentFor is a machine that takes test jobs and answered that long ago.
func silentFor(d time.Duration) *model.Runner {
	rn, at := machine("alice"), utc.Now().Add(-d)
	rn.Name, rn.LastSeenAt, rn.Status.TestJobs = "laptop", &at, true
	return rn
}

func TestMongo_TheOnlyMachineIsGone(t *testing.T) {
	for name, died := range map[string]bool{"before it took the job": false, "while it ran the job": true} {
		r, task, rn := setupRails(t), bson.NewObjectID(), silentFor(15*time.Hour)
		r.machine = func() *model.Runner { return rn }
		r.handOver(t, task, first)
		if died {
			require.NotNil(t, r.take(t, rn), name)
			_, err := r.db.Collection("test_jobs").UpdateMany(r.ctx, bson.D{}, bson.D{{Key: "$set", Value: bson.D{{Key: "beatAt", Value: utc.Now().Add(-10 * time.Hour)}}}})
			require.NoError(t, err, name)
		}
		d, _ := r.look(t, task)
		assert.Empty(t, d.comments, name)
		assert.Equal(t, testtrain.Waiting, r.job(t, first).State, "%s: a laptop at night", name)

		rn = silentFor(17 * time.Hour)
		d, reviewed := r.look(t, task)
		assert.Equal(t, testtrain.Broken, r.job(t, first).State, name)
		require.Len(t, d.comments, 1, name)
		assert.Contains(t, d.comments[0], "has answered for 16 hours, the last one was laptop", name)
		assert.Equal(t, taskmodel.StatusReview, d.t.Status, name)
		assert.False(t, reviewed, name)
		standing, err := r.board.OfTask(r.ctx, task)
		require.NoError(t, err, name)
		assert.Empty(t, testtrain.OpenKinds(standing, first), "%s: a review may be started by hand", name)
		assert.Empty(t, testtrain.FailedKinds(standing, first), name)
	}
}

// What a hello said is stored, read back and understood.
func TestMongo_AStoredHello(t *testing.T) {
	r := setupRails(t)
	ctx := actor.WithOwner(r.ctx, "alice")
	store, rn, now := runnerstore.NewMongoStorage(r.db), machine("alice"), utc.Now()
	require.NoError(t, store.Create(ctx, rn))
	for m := 0; m <= 121; m++ {
		all, err := store.FindActive(ctx)
		require.NoError(t, err)
		require.Len(t, all, 1)
		at := now.Add(time.Duration(m) * time.Minute)
		st := &model.Status{TestJobs: true, TestsHeld: model.HeldByJob}
		st.HoldTests(all[0], at)
		require.NoError(t, store.Touch(ctx, rn.ID, st, at))
		all, err = store.FindActive(ctx)
		require.NoError(t, err)
		assert.Equal(t, m == 121, testtrain.NoTaker(all, at) != "", "minute %d", m)
	}
}

func TestMongo_TheOnlyMachineHoldsBack(t *testing.T) {
	r, task, rn := setupRails(t), bson.NewObjectID(), silentFor(0)
	since := utc.Now().Add(-time.Hour)
	rn.Status.TestsHeld, rn.Status.TestsHeldSince = model.HeldByDisk, &since
	r.machine = func() *model.Runner { return rn }
	r.handOver(t, task, first)
	d, _ := r.look(t, task)
	assert.Empty(t, d.comments)
	assert.Equal(t, testtrain.Waiting, r.job(t, first).State)

	since = utc.Now().Add(-3 * time.Hour)
	d, reviewed := r.look(t, task)
	assert.Equal(t, testtrain.Broken, r.job(t, first).State)
	require.Len(t, d.comments, 1)
	assert.Contains(t, d.comments[0], "the disk of the computer is full: laptop")
	assert.Equal(t, taskmodel.StatusReview, d.t.Status)
	assert.False(t, reviewed)
	standing, err := r.board.OfTask(r.ctx, task)
	require.NoError(t, err)
	assert.Empty(t, testtrain.OpenKinds(standing, first), "a review may be started by hand")
	assert.Empty(t, testtrain.FailedKinds(standing, first))
}

// The machine wakes up and takes the job after the look read that it was silent.
func TestMongo_BackBeforeItIsGivenUp(t *testing.T) {
	r, task := setupRails(t), bson.NewObjectID()
	r.handOver(t, task, first)
	r.machine = func() *model.Runner {
		rn := silentFor(17 * time.Hour)
		require.NotNil(t, r.take(t, rn))
		require.NotEmpty(t, testtrain.NoTaker([]*model.Runner{rn}, utc.Now()))
		return rn
	}
	d, _ := r.look(t, task)
	assert.Empty(t, d.comments)
	assert.Equal(t, testtrain.Running, r.job(t, first).State)
}
