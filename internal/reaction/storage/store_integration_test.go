//go:build integration

package storage_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/reaction"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

var (
	second = strings.Repeat("b2", 20)
)

func newStore(t *testing.T) *reaction.Store {
	t.Helper()
	ses := dockermongo.SharedSession(t, "test_reaction")
	s := reaction.NewStore(ses)
	require.NoError(t, s.EnsureIndexes(context.Background()))
	return s
}

func TestStore_OneRecordPerCommitAndKind(t *testing.T) {
	s, task := newStore(t), bson.NewObjectID()
	ctx := tenant.Set(context.Background(), "alice")
	var wg sync.WaitGroup
	var stored atomic.Int32
	for range 8 {
		wg.Go(func() {
			_, isNew, err := s.Request(ctx, request(task, first, tasktier.ReviewCheck, tasktier.HoldsNone))
			assert.NoError(t, err)
			if isNew {
				stored.Add(1)
			}
		})
	}
	wg.Wait()
	assert.Equal(t, int32(1), stored.Load(), "one of them stored it, the others found it")
	_, _, err := s.Request(ctx, request(task, first, tasktier.ReviewSecurity, tasktier.HoldsNone))
	require.NoError(t, err)
	all, err := s.ByTask(ctx, task)
	require.NoError(t, err)
	assert.Len(t, all, 2)

	r, isNew, err := s.Request(ctx, request(task, first, tasktier.ReviewCheck, tasktier.HoldsMerge))
	require.NoError(t, err)
	assert.False(t, isNew)
	assert.Equal(t, tasktier.HoldsMerge, r.Holds, "a hold only gets stricter")

	other, err := s.ByTask(tenant.Set(context.Background(), "bob"), task)
	require.NoError(t, err)
	assert.Empty(t, other)
	_, err = s.ByTask(context.Background(), task)
	require.Error(t, err, "no tenant, no records")
}

// Only a back that counts and is about the current work stands.
func TestStore_BackStands(t *testing.T) {
	s, ctx := newStore(t), tenant.Set(context.Background(), "alice")
	for name, tc := range map[string]struct {
		holds, verdict string
		newer, want    bool
	}{
		"a back":                     {tasktier.HoldsMerge, taskmodel.ReviewBack, false, true},
		"an ok":                      {tasktier.HoldsMerge, taskmodel.ReviewOK, false, false},
		"advice":                     {tasktier.HoldsNone, taskmodel.ReviewBack, false, false},
		"a newer commit replaced it": {tasktier.HoldsMerge, taskmodel.ReviewBack, true, false},
	} {
		task := bson.NewObjectID()
		r, _, err := s.Request(ctx, request(task, first, tasktier.ReviewSecurity, tc.holds))
		require.NoError(t, err)
		run := bson.NewObjectID()
		ok, err := s.AddAttempt(ctx, r.ID, 0, &reaction.Attempt{RunID: run, StartedAt: utc.Now()})
		require.NoError(t, err)
		require.True(t, ok)
		ok, err = s.Settle(ctx, r.ID, run, &taskmodel.Review{Verdict: tc.verdict}, 1, false, utc.Now())
		require.NoError(t, err)
		require.True(t, ok)
		if tc.newer {
			require.NoError(t, s.Retire(ctx, task, "acme/shop", []string{second}))
		}
		got, err := s.BackStands(ctx, task)
		require.NoError(t, err)
		assert.Equal(t, tc.want, got, name)
		got, err = s.BackStands(tenant.Set(ctx, "bob"), task)
		require.NoError(t, err)
		assert.False(t, got)
	}
}

// An old review that is current holds the task: newer ones do not push it out.
func TestStore_ACurrentRecordIsListedHoweverOld(t *testing.T) {
	s, task := newStore(t), bson.NewObjectID()
	ctx := tenant.Set(context.Background(), "alice")
	old, _, err := s.Request(ctx, request(task, first, tasktier.ReviewCheck, tasktier.HoldsBoth))
	require.NoError(t, err)
	for i := range 60 {
		r := request(task, fmt.Sprintf("%040x", i), tasktier.ReviewCheck, tasktier.HoldsNone)
		r.Repo, r.Stale = "acme/site", i < 55
		_, _, err = s.Request(ctx, r)
		require.NoError(t, err)
	}
	all, err := s.ByTask(ctx, task)
	require.NoError(t, err)
	require.Len(t, all, 1+5+50, "all the current ones and the newest 50 of the replaced")
	assert.Equal(t, old.ID, all[len(all)-1].ID, "newest first")
	_, err = s.Requests(context.Background(), task)
	require.Error(t, err, "no tenant, no records")
}

func TestStore_ANewCommitMakesTheOldOnesStale(t *testing.T) {
	s, task := newStore(t), bson.NewObjectID()
	ctx := tenant.Set(context.Background(), "alice")
	old, _, err := s.Request(ctx, request(task, first, tasktier.ReviewCheck, tasktier.HoldsBoth))
	require.NoError(t, err)
	run := bson.NewObjectID()
	ok, err := s.AddAttempt(ctx, old.ID, 0, &reaction.Attempt{RunID: run, Model: "claude-sonnet-5-6", StartedAt: utc.Now()})
	require.NoError(t, err)
	require.True(t, ok)
	_, _, err = s.Request(ctx, request(task, second, tasktier.ReviewCheck, tasktier.HoldsBoth))
	require.NoError(t, err)
	require.NoError(t, s.Retire(ctx, task, "acme/shop", []string{second}))

	got, err := s.Get(ctx, old.ID)
	require.NoError(t, err)
	assert.True(t, got.Stale)
	ok, err = s.Settle(ctx, old.ID, run, &taskmodel.Review{Verdict: taskmodel.ReviewOK}, 3, false, utc.Now())
	require.NoError(t, err)
	assert.False(t, ok, "its verdict comes too late")

	// The branch goes back to the first commit: its stopped reviewer does not count.
	_, err = s.EndAttempt(ctx, old.ID, run, "a newer commit replaced this one")
	require.NoError(t, err)
	again, _, err := s.Request(ctx, request(task, first, tasktier.ReviewCheck, tasktier.HoldsBoth))
	require.NoError(t, err)
	assert.Equal(t, old.ID, again.ID)
	got, err = s.Get(ctx, old.ID)
	require.NoError(t, err)
	assert.False(t, got.Stale)
	assert.Empty(t, got.Attempts)
}

func TestStore_OnlyTheCurrentAttemptSettles(t *testing.T) {
	s, task := newStore(t), bson.NewObjectID()
	ctx := tenant.Set(context.Background(), "alice")
	r, _, err := s.Request(ctx, request(task, first, tasktier.ReviewCheck, tasktier.HoldsBoth))
	require.NoError(t, err)
	one, two := bson.NewObjectID(), bson.NewObjectID()
	add := func(n int, run bson.ObjectID) bool {
		ok, aerr := s.AddAttempt(ctx, r.ID, n, &reaction.Attempt{RunID: run, Model: "claude-sonnet-5-6", StartedAt: utc.Now()})
		require.NoError(t, aerr)
		return ok
	}
	require.True(t, add(0, one))
	assert.False(t, add(0, two), "a repeated start adds nothing")
	ok, err := s.EndAttempt(ctx, r.ID, one, "no verdict within 30 minutes")
	require.NoError(t, err)
	require.True(t, ok)
	require.True(t, add(1, two))

	woken, round := 0, 3
	v := &reaction.Verdicts{Store: s, Wake: func(context.Context, bson.ObjectID) error { woken++; return nil }, Log: zap.NewNop()}
	said := &taskmodel.Review{Verdict: taskmodel.ReviewOK, Summary: "fine", SHA: second}
	require.ErrorIs(t, v.Settle(ctx, r.ID, one, said, round), reaction.ErrNotWaiting, "its time was over")
	require.NoError(t, v.Settle(ctx, r.ID, two, said, round))
	require.ErrorIs(t, v.Settle(ctx, r.ID, two, &taskmodel.Review{Verdict: taskmodel.ReviewBack, Summary: "no", Points: []taskmodel.ReviewPoint{{Severity: "blocker", What: "it breaks", Likelihood: "now"}}}, round), reaction.ErrNotWaiting, "a verdict is given once")
	assert.Equal(t, 1, woken)

	got, err := s.Get(ctx, r.ID)
	require.NoError(t, err)
	assert.Equal(t, reaction.StateOK, got.State)
	assert.Equal(t, round, *got.Round)
	assert.Equal(t, first, got.Verdict.SHA, "the record says which commit was read, not the runner")
	ok, err = s.GiveUp(ctx, r.ID, bson.NilObjectID, reaction.StateExpired, "late")
	require.NoError(t, err)
	assert.False(t, ok)
}

// A verdict that was advice and comes to hold something is about the round it is
// asked for then. One asked for again as it is keeps its round.
func TestStore_AVerdictThatComesToCountIsOfTheNewRound(t *testing.T) {
	s, task := newStore(t), bson.NewObjectID()
	ctx := tenant.Set(context.Background(), "alice")
	r, _, err := s.Request(ctx, request(task, first, tasktier.ReviewCheck, tasktier.HoldsNone))
	require.NoError(t, err)
	run, at := bson.NewObjectID(), utc.Now().Add(-time.Hour).Truncate(time.Millisecond)
	ok, err := s.AddAttempt(ctx, r.ID, 0, &reaction.Attempt{RunID: run, StartedAt: at})
	require.NoError(t, err)
	require.True(t, ok)
	ok, err = s.Settle(ctx, r.ID, run, &taskmodel.Review{Verdict: taskmodel.ReviewBack}, 3, false, at)
	require.NoError(t, err)
	require.True(t, ok)
	round := 5
	again := func(holds string) *reaction.Record {
		q := request(task, first, tasktier.ReviewCheck, holds)
		q.Round = &round
		return q
	}
	_, _, err = s.Request(ctx, again(tasktier.HoldsNone))
	require.NoError(t, err)
	got, err := s.Get(ctx, r.ID)
	require.NoError(t, err)
	assert.Equal(t, 3, *got.Round)
	_, _, err = s.Request(ctx, again(tasktier.HoldsBoth))
	require.NoError(t, err)
	got, err = s.Get(ctx, r.ID)
	require.NoError(t, err)
	assert.Equal(t, 5, *got.Round)
	assert.Equal(t, at, got.EndedAt.UTC())
}
