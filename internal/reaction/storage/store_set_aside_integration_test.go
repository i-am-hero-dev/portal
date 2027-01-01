//go:build integration

package storage_test

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/reaction"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// The verdict was given while the commit was not known as work of the task. When it is
// asked for again the review is a new one, with attempts and effects of its own.
func TestStore_ASetAsideReviewIsAskedAgain(t *testing.T) {
	s, ctx := newStore(t), tenant.Set(context.Background(), "alice")
	for _, verdict := range []string{taskmodel.ReviewOK, taskmodel.ReviewBack} {
		task, run := bson.NewObjectID(), bson.NewObjectID()
		old, _, err := s.Request(ctx, request(task, first, tasktier.ReviewCheck, tasktier.HoldsBoth))
		require.NoError(t, err)
		_, err = s.AddAttempt(ctx, old.ID, 0, &reaction.Attempt{RunID: run, StartedAt: utc.Now()})
		require.NoError(t, err)
		_, err = s.Settle(ctx, old.ID, run, &taskmodel.Review{Verdict: verdict}, 1, false, utc.Now())
		require.NoError(t, err)
		aside := &taskmodel.Review{Verdict: verdict}
		aside.SetAside()
		require.NoError(t, s.Beside(ctx, old.ID, aside))
		got, err := s.Get(ctx, old.ID)
		require.NoError(t, err)
		require.True(t, got.Verdict.Foreign, verdict)
		stands, err := s.BackStands(ctx, task)
		require.NoError(t, err)
		assert.False(t, stands)
		_, _, err = s.Request(ctx, request(task, first, tasktier.ReviewCheck, tasktier.HoldsBoth))
		require.Error(t, err, "its verdict is not on the task yet")
		found, isNew, err := s.Request(ctx, request(task, first, tasktier.ReviewCheck, tasktier.HoldsBoth))
		require.Error(t, err, "however often it is asked")
		assert.False(t, isNew)
		assert.Equal(t, old.ID, found.ID, "the caller has it finished")
		_, err = s.Get(ctx, old.ID)
		require.NoError(t, err)
		require.NoError(t, s.Finished(ctx, old.ID))

		var wg sync.WaitGroup
		var stored atomic.Int32
		for range 8 {
			wg.Go(func() {
				_, isNew, rerr := s.Request(ctx, request(task, first, tasktier.ReviewCheck, tasktier.HoldsBoth))
				assert.NoError(t, rerr)
				if isNew {
					stored.Add(1)
				}
			})
		}
		wg.Wait()
		assert.Equal(t, int32(1), stored.Load())
		all, err := s.ByTask(ctx, task)
		require.NoError(t, err)
		require.Len(t, all, 1)
		assert.NotEqual(t, old.ID, all[0].ID)
		assert.Equal(t, reaction.StateRequested, all[0].State)
		assert.Empty(t, all[0].Attempts)
	}
}

// The review of the new head is there already when a report still names the old one.
func TestStore_ACommitLeftOut(t *testing.T) {
	s, task := newStore(t), bson.NewObjectID()
	ctx := tenant.Set(context.Background(), "alice")
	left := func(shas ...string) []string {
		r := request(task, second, tasktier.ReviewCodex, tasktier.HoldsBoth)
		r.Left = shas
		_, _, err := s.Request(ctx, r)
		require.NoError(t, err)
		all, err := s.ByTask(ctx, task)
		require.NoError(t, err)
		require.Len(t, all, 1)
		return all[0].Left
	}
	assert.Empty(t, left())
	assert.Equal(t, []string{first}, left(first))
	assert.Equal(t, []string{first}, left(first), "once")
	assert.Equal(t, []string{first}, left(), "a report that does not name it takes nothing back")
}

// The record is there already when a plan leaves a commit out as closed-only.
func TestMongo_RequestAddsWhatWasSkipped(t *testing.T) {
	s, task := newStore(t), bson.NewObjectID()
	ctx := tenant.Set(context.Background(), "alice")
	skip := func(sha string) reaction.Skip { return reaction.Skip{Repo: "acme/shop", SHA: sha} }
	skipped := func(shas ...reaction.Skip) []reaction.Skip {
		r := request(task, second, tasktier.ReviewCodex, tasktier.HoldsBoth)
		r.Skipped = shas
		_, _, err := s.Request(ctx, r)
		require.NoError(t, err)
		all, err := s.ByTask(ctx, task)
		require.NoError(t, err)
		require.Len(t, all, 1)
		return all[0].Skipped
	}
	assert.Empty(t, skipped())
	assert.Equal(t, []reaction.Skip{skip(first)}, skipped(skip(first)))
	assert.Equal(t, []reaction.Skip{skip(first)}, skipped(skip(first)), "once")
	assert.Equal(t, []reaction.Skip{skip(first)}, skipped(), "a plan without it takes nothing back")
}

// A review for the release alone and one of the task at the same commit are two records:
// neither takes the place of the other, and work of the task retires only its own.
func TestStore_AReviewForTheReleaseAloneIsItsOwn(t *testing.T) {
	s, ctx, task := newStore(t), tenant.Set(context.Background(), "alice"), bson.NewObjectID()
	alone := func() *reaction.Record {
		r := request(task, first, tasktier.ReviewCheck, tasktier.HoldsNone)
		r.ForRelease = true
		return r
	}
	fix, isNew, err := s.Request(ctx, alone())
	require.NoError(t, err)
	require.True(t, isNew)
	own, isNew, err := s.Request(ctx, request(task, first, tasktier.ReviewCheck, tasktier.HoldsBoth))
	require.NoError(t, err)
	require.True(t, isNew)
	assert.NotEqual(t, fix.ID, own.ID)
	assert.True(t, own.HoldsMerge())

	again, isNew, err := s.Request(ctx, alone())
	require.NoError(t, err)
	assert.False(t, isNew)
	assert.Equal(t, fix.ID, again.ID)
	assert.False(t, again.HoldsMerge() || again.HoldsClose())

	run, aside := bson.NewObjectID(), &taskmodel.Review{Verdict: taskmodel.ReviewOK}
	_, err = s.AddAttempt(ctx, fix.ID, 0, &reaction.Attempt{RunID: run, StartedAt: utc.Now()})
	require.NoError(t, err)
	_, err = s.Settle(ctx, fix.ID, run, aside, 1, false, utc.Now())
	require.NoError(t, err)
	aside.SetAside()
	require.NoError(t, s.Beside(ctx, fix.ID, aside))
	require.NoError(t, s.Finished(ctx, fix.ID))
	again, isNew, err = s.Request(ctx, alone())
	require.NoError(t, err)
	assert.False(t, isNew, "the plan is repeated")
	assert.Equal(t, fix.ID, again.ID)

	require.NoError(t, s.Retire(ctx, task, own.Repo, []string{}))
	got, err := s.Get(ctx, fix.ID)
	require.NoError(t, err)
	assert.False(t, got.Stale)
	got, err = s.Get(ctx, own.ID)
	require.NoError(t, err)
	assert.True(t, got.Stale)
}
