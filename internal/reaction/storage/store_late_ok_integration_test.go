//go:build integration

package storage_test

import (
	"context"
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

// A saved ok that became late before it was posted is replaced, and holds like the back.
func TestStore_BesideStoresALateOk(t *testing.T) {
	s, run := newStore(t), bson.NewObjectID()
	ctx := tenant.Set(context.Background(), "alice")
	r, _, err := s.Request(ctx, request(bson.NewObjectID(), first, tasktier.ReviewCheck, tasktier.HoldsBoth))
	require.NoError(t, err)
	_, err = s.AddAttempt(ctx, r.ID, 0, &reaction.Attempt{RunID: run, StartedAt: utc.Now()})
	require.NoError(t, err)
	_, err = s.Settle(ctx, r.ID, run, &taskmodel.Review{Verdict: taskmodel.ReviewOK}, 2, false, utc.Now())
	require.NoError(t, err)

	late := &taskmodel.Review{Verdict: taskmodel.ReviewOK, WasBack: true}
	require.True(t, late.LeavesBack([]*taskmodel.Comment{{AuthorID: "other", Review: &taskmodel.Review{Verdict: taskmodel.ReviewBack}}}, first, ""))
	require.NoError(t, s.Beside(ctx, r.ID, late))

	got, err := s.Get(ctx, r.ID)
	require.NoError(t, err)
	assert.Equal(t, reaction.StateBack, got.State, "it holds with the back")
	assert.True(t, got.Verdict.Late)
}
