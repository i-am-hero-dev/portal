//go:build integration

package storage_test

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/tenant"
)

// A replaced review that still runs is found to be stopped, also behind more newer
// replaced ones than ByTask lists. One that was stopped is not.
func TestStore_AReplacedReviewAtWorkIsFoundHoweverOld(t *testing.T) {
	s, task := newStore(t), bson.NewObjectID()
	ctx := tenant.Set(t.Context(), "alice")
	old, _, err := s.Request(ctx, request(task, first, tasktier.ReviewCheck, tasktier.HoldsBoth))
	require.NoError(t, err)
	run := bson.NewObjectID()
	_, err = s.AddAttempt(ctx, old.ID, 0, &reaction.Attempt{RunID: run})
	require.NoError(t, err)
	found, err := s.AtWork(ctx, task)
	require.NoError(t, err)
	assert.Empty(t, found, "nothing replaced it")
	for i := range 55 {
		r := request(task, fmt.Sprintf("%040x", i), tasktier.ReviewCheck, tasktier.HoldsNone)
		r.Stale = true
		_, _, err = s.Request(ctx, r)
		require.NoError(t, err)
	}
	require.NoError(t, s.Retire(ctx, task, old.Repo, []string{second}))

	found, err = s.AtWork(ctx, task)
	require.NoError(t, err)
	require.Len(t, found, 1)
	assert.Equal(t, old.ID, found[0].ID)
	found, err = s.AtWork(tenant.Set(t.Context(), "bob"), task)
	require.NoError(t, err)
	assert.Empty(t, found)
	_, err = s.EndAttempt(ctx, old.ID, run, "a newer commit replaced this one")
	require.NoError(t, err)
	found, err = s.AtWork(ctx, task)
	require.NoError(t, err)
	assert.Empty(t, found)
}
