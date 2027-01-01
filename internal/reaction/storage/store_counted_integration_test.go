//go:build integration

package storage_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/reaction"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/tenant"
)

// A replaced record with a verdict counts for the round however many came after it.
func TestStore_AnOldVerdictStaysInTheHistory(t *testing.T) {
	s, task, run := newStore(t), bson.NewObjectID(), bson.NewObjectID()
	ctx := tenant.Set(t.Context(), "alice")
	old, _, err := s.Request(ctx, request(task, first, tasktier.ReviewCheck, tasktier.HoldsBoth))
	require.NoError(t, err)
	_, err = s.AddAttempt(ctx, old.ID, 0, &reaction.Attempt{RunID: run})
	require.NoError(t, err)
	ok, err := s.Settle(ctx, old.ID, run, &taskmodel.Review{Verdict: taskmodel.ReviewOK, DecidedAt: old.CreatedAt}, 1, false, old.CreatedAt)
	require.NoError(t, err)
	require.True(t, ok)
	for i := range 52 {
		_, _, err = s.Request(ctx, request(task, bson.NewObjectID().Hex()+"0000000000000000", tasktier.ReviewCheck, tasktier.HoldsBoth))
		require.NoError(t, err, i)
	}
	require.NoError(t, s.Retire(ctx, task, "acme/shop", []string{}))

	all, err := s.ByTask(ctx, task)

	require.NoError(t, err)
	assert.Len(t, all, 51, "the newest replaced ones and the one with a verdict")
	round, err := reaction.RoundOf(ctx, s, task, nil)
	require.NoError(t, err)
	assert.Equal(t, 2, round)
	require.NoError(t, s.Published(ctx, old.ID, run))
	round, err = reaction.RoundOf(ctx, s, task, nil)
	require.NoError(t, err)
	assert.Equal(t, 1, round, "published: its comment alone counts")
}
