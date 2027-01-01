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

// settled is a new record that has the verdict of its first reviewer.
func settled(ctx context.Context, t *testing.T, s *reaction.Store, rv *taskmodel.Review, round int, file bool) *reaction.Record {
	t.Helper()
	r, _, err := s.Request(ctx, request(bson.NewObjectID(), first, tasktier.ReviewSecurity, tasktier.HoldsBoth))
	require.NoError(t, err)
	run := bson.NewObjectID()
	_, err = s.AddAttempt(ctx, r.ID, 0, &reaction.Attempt{RunID: run, Model: "claude-sonnet-5-6", StartedAt: utc.Now()})
	require.NoError(t, err)
	ok, err := s.Settle(ctx, r.ID, run, rv, round, file, utc.Now())
	require.NoError(t, err)
	require.True(t, ok)
	got, err := s.Get(ctx, r.ID)
	require.NoError(t, err)
	return got
}

// An ok made of a back leaves the back of another reviewer: the review holds with it.
func TestStore_TheStateOfAVerdict(t *testing.T) {
	s, ctx := newStore(t), tenant.Set(t.Context(), "alice")
	turned := func() *taskmodel.Review {
		rv := &taskmodel.Review{Verdict: taskmodel.ReviewBack, Summary: "read it", Points: []taskmodel.ReviewPoint{
			{Severity: taskmodel.SeverityShould, Likelihood: taskmodel.LikelyTheoretical, What: "a rare order"}}}
		require.NoError(t, rv.Normalize())
		require.Equal(t, taskmodel.ReviewOK, rv.Verdict)
		return rv
	}
	beside := turned()
	other := &taskmodel.Comment{AuthorID: "tok#codex-run-1", Review: &taskmodel.Review{Verdict: taskmodel.ReviewBack, SHA: first}}
	require.True(t, beside.LeavesBack([]*taskmodel.Comment{other}, first, ""))
	for name, tc := range map[string]struct {
		said *taskmodel.Review
		want string
	}{
		"an ok":                              {&taskmodel.Review{Verdict: taskmodel.ReviewOK}, reaction.StateOK},
		"a back":                             {&taskmodel.Review{Verdict: taskmodel.ReviewBack}, reaction.StateBack},
		"an ok made of a back":               {turned(), reaction.StateOK},
		"the same beside the back of others": {beside, reaction.StateBack},
	} {
		for _, file := range []bool{false, true} {
			got := settled(ctx, t, s, tc.said, 2, file)
			assert.Equal(t, tc.want, got.State, name)
			assert.Equal(t, 2, *got.Round, name)
			assert.Equal(t, file, got.FileFollowUps, name)
			assert.Equal(t, tc.said.Late, got.Verdict.Late, name)
			assert.Equal(t, tc.said.FollowUps, got.Verdict.FollowUps, name)
			assert.Empty(t, got.Verdict.FollowUpTask, name)
		}
	}
}

// Beside puts only a back right, and Drop takes only a record that still waits.
func TestStore_ASettledRecordStays(t *testing.T) {
	s, ctx := newStore(t), tenant.Set(t.Context(), "alice")
	r := settled(ctx, t, s, &taskmodel.Review{Verdict: taskmodel.ReviewOK, Summary: "fine"}, 0, false)
	require.NoError(t, s.Beside(ctx, r.ID, &taskmodel.Review{Verdict: taskmodel.ReviewBack, Summary: "no"}))
	require.NoError(t, s.Drop(ctx, r.ID))
	got, err := s.Get(ctx, r.ID)
	require.NoError(t, err)
	assert.False(t, got.Stale)
	assert.Equal(t, reaction.StateOK, got.State)
	assert.Equal(t, "fine", got.Verdict.Summary)

	r = settled(ctx, t, s, &taskmodel.Review{Verdict: taskmodel.ReviewBack, Summary: "no"}, 0, false)
	require.NoError(t, s.Beside(ctx, r.ID, &taskmodel.Review{Verdict: taskmodel.ReviewOK, Summary: "beside an ok", Late: true}))
	got, err = s.Get(ctx, r.ID)
	require.NoError(t, err)
	assert.Equal(t, reaction.StateOK, got.State, "a back that was stored before the ok came")
	assert.True(t, got.Verdict.Late)
}

// A back at a commit of another task is kept as a back and holds nothing.
func TestStore_ASetAsideBackHoldsNothing(t *testing.T) {
	s, ctx := newStore(t), tenant.Set(t.Context(), "alice")
	back := &taskmodel.Review{Verdict: taskmodel.ReviewBack, Summary: "wrong commit", SHA: first}
	back.SetAside()
	got := settled(ctx, t, s, back, 0, false)
	assert.Equal(t, reaction.StateBack, got.State)
	assert.True(t, got.Verdict.Late && got.Verdict.Foreign)
	assert.Empty(t, got.Verdict.SHA)
	assert.False(t, got.HoldsClose() || got.HoldsMerge())
	holds, err := s.BackStands(ctx, got.TaskID)
	require.NoError(t, err)
	assert.False(t, holds)
}
