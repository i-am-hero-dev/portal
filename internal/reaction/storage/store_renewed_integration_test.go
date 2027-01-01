//go:build integration

package storage_test

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/tenant"
)

// A renewal between the read of a step and its write: the write of the older workflow is
// refused, that of the new one is taken. A record from before the count has renewal 0.
func TestMongo_ARenewedRequestRefusesTheOldWorkflow(t *testing.T) {
	s, task, run := newStore(t), bson.NewObjectID(), bson.NewObjectID()
	ctx := tenant.Set(t.Context(), "alice")
	old := reaction.ForRenewal(ctx, 0)
	r, _, err := s.Request(ctx, request(task, first, tasktier.ReviewCheck, tasktier.HoldsBoth))
	require.NoError(t, err)
	ok, err := s.AddAttempt(old, r.ID, 0, &reaction.Attempt{RunID: run})
	require.NoError(t, err)
	require.True(t, ok)
	_, err = s.EndAttempt(ctx, r.ID, run, "no verdict")
	require.NoError(t, err)
	require.NoError(t, s.Retire(ctx, task, r.Repo, []string{second}))
	again, _, err := s.Request(ctx, request(task, first, tasktier.ReviewCheck, tasktier.HoldsBoth))
	require.NoError(t, err)
	require.Equal(t, 1, again.Renewals)

	ok, err = s.AddAttempt(old, r.ID, 0, &reaction.Attempt{RunID: bson.NewObjectID()})
	require.NoError(t, err)
	assert.False(t, ok, "an older step adds no reviewer")
	ok, err = s.GiveUp(old, r.ID, bson.NilObjectID, reaction.StateExpired, "late")
	require.NoError(t, err)
	assert.False(t, ok, "an older step gives nothing up")

	ok, err = s.AddAttempt(reaction.ForRenewal(ctx, 1), r.ID, 0, &reaction.Attempt{RunID: bson.NewObjectID()})
	require.NoError(t, err)
	assert.True(t, ok)
	got, err := s.Get(ctx, r.ID)
	require.NoError(t, err)
	assert.Equal(t, 1, got.Renewals)
	assert.Equal(t, reaction.StateRequested, got.State)
}

// Two requests for a replaced commit at the same moment renew it once.
func TestMongo_TwoRequestsRenewOnce(t *testing.T) {
	s, task := newStore(t), bson.NewObjectID()
	ctx := tenant.Set(t.Context(), "alice")
	r, _, err := s.Request(ctx, request(task, first, tasktier.ReviewCheck, tasktier.HoldsBoth))
	require.NoError(t, err)
	for round := range 5 {
		require.NoError(t, s.Retire(ctx, task, r.Repo, []string{second}))
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(func() {
				_, _, err := s.Request(ctx, request(task, first, tasktier.ReviewCheck, tasktier.HoldsBoth))
				assert.NoError(t, err)
			})
		}
		wg.Wait()
		got, err := s.Get(ctx, r.ID)
		require.NoError(t, err)
		require.Equal(t, round+1, got.Renewals)
		require.False(t, got.Stale)
	}
}
