//go:build integration

package tierpredict_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/tierpredict"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

func newStore(t *testing.T) *tierpredict.MongoStore {
	t.Helper()
	c, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Stop() })
	ses := mg.NewSessionBuilder(c.URI, "test_tierpredict")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	s := tierpredict.NewMongoStore(ses)
	require.NoError(t, s.EnsureIndexes(context.Background()))
	return s
}

func TestMongoStore_StateMovesAreCompareAndSet(t *testing.T) {
	s := newStore(t)
	ctx := tenant.Set(context.Background(), "u1")
	task := bson.NewObjectID().Hex()

	require.NoError(t, s.Start(ctx, &tierpredict.Run{TaskID: task, Gen: "g1"}))
	ok, err := s.Move(ctx, task, "g1", []string{tierpredict.StateRunning}, tierpredict.StateProposed, nil)
	require.NoError(t, err)
	assert.True(t, ok)
	ok, err = s.Move(ctx, task, "g1", []string{tierpredict.StateRunning}, tierpredict.StateApplied, nil)
	require.NoError(t, err)
	assert.False(t, ok, "a second finish of the same run changes nothing")

	// A newer run supersedes the proposal.
	require.NoError(t, s.Start(ctx, &tierpredict.Run{TaskID: task, Gen: "g2"}))
	old, err := s.Get(ctx, task, "g1")
	require.NoError(t, err)
	assert.Equal(t, tierpredict.StateSuperseded, old.State)
	latest, err := s.Latest(ctx, task)
	require.NoError(t, err)
	assert.Equal(t, "g2", latest.Gen)
}

func TestMongoStore_ReserveChildKeepsTheFirstAndNeedsAnAcceptingRun(t *testing.T) {
	s := newStore(t)
	ctx := tenant.Set(context.Background(), "u1")
	task := bson.NewObjectID().Hex()
	require.NoError(t, s.Start(ctx, &tierpredict.Run{TaskID: task, Gen: "g1"}))
	_, err := s.ReserveChild(ctx, task, "g1", "a", "first")
	require.Error(t, err, "a run that is not accepting reserves nothing")
	moved, err := s.Move(ctx, task, "g1", []string{tierpredict.StateRunning}, tierpredict.StateAccepting, nil)
	require.NoError(t, err)
	require.True(t, moved)
	got, err := s.ReserveChild(ctx, task, "g1", "a", "first")
	require.NoError(t, err)
	assert.Equal(t, "first", got)
	got, err = s.ReserveChild(ctx, task, "g1", "a", "second")
	require.NoError(t, err)
	assert.Equal(t, "first", got, "the loser gets the winner's id")
}

func TestMongoStore_TenantsAreApart(t *testing.T) {
	s := newStore(t)
	task := bson.NewObjectID().Hex()
	require.NoError(t, s.Start(tenant.Set(context.Background(), "u1"), &tierpredict.Run{TaskID: task, Gen: "g1"}))
	_, err := s.Get(tenant.Set(context.Background(), "u2"), task, "g1")
	require.ErrorIs(t, err, tierpredict.ErrNoRun)
	_, err = s.Get(context.Background(), task, "g1")
	require.Error(t, err, "no tenant, no read")
}

func TestMongoStore_ListSplitRunsIsPerTenantAndOnlyProposals(t *testing.T) {
	s := newStore(t)
	u1, u2 := tenant.Set(context.Background(), "u1"), tenant.Set(context.Background(), "u2")
	a, b := bson.NewObjectID().Hex(), bson.NewObjectID().Hex()
	require.NoError(t, s.Start(u1, &tierpredict.Run{TaskID: a, Gen: "g1"}))
	require.NoError(t, s.Start(u1, &tierpredict.Run{TaskID: b, Gen: "g1"}))
	require.NoError(t, s.Start(u2, &tierpredict.Run{TaskID: a, Gen: "g2"}))
	parts := bson.D{{Key: "parts", Value: []tierpredict.Part{{ID: "a", Title: "A", Tier: "fix"}, {ID: "b", Title: "B", Tier: "infra"}}}}
	for _, ctx := range []context.Context{u1, u2} {
		ok, err := s.Move(ctx, a, map[bool]string{true: "g1", false: "g2"}[ctx == u1], []string{tierpredict.StateRunning}, tierpredict.StateProposed, parts)
		require.NoError(t, err)
		require.True(t, ok)
	}
	got, err := s.ListSplitRuns(u1)
	require.NoError(t, err)
	require.Len(t, got, 1, "the other tenant's and the plain run are not listed")
	assert.Equal(t, a, got[0].TaskID)
	assert.Equal(t, tierpredict.StateProposed, got[0].State)
	_, err = s.ListSplitRuns(context.Background())
	require.Error(t, err)
}

// Several Starts at once, in any interleaving: the newest run stays current
// and every older one ends superseded, never running beside it.
func TestMongoStore_ConcurrentStartsKeepTheNewest(t *testing.T) {
	s := newStore(t)
	ctx := tenant.Set(context.Background(), "u1")
	task := bson.NewObjectID().Hex()
	gens := []string{"g1", "g2", "g3", "g4", "g5"}
	var wg sync.WaitGroup
	for _, g := range gens {
		wg.Add(1)
		go func() {
			defer wg.Done()
			assert.NoError(t, s.Start(ctx, &tierpredict.Run{TaskID: task, Gen: g}))
		}()
	}
	wg.Wait()
	for _, g := range gens {
		run, err := s.Get(ctx, task, g)
		require.NoError(t, err)
		if g == "g5" {
			assert.Equal(t, tierpredict.StateRunning, run.State)
		} else {
			assert.Equal(t, tierpredict.StateSuperseded, run.State, g)
		}
	}
}

// Several activities reserving the same part get the same id.
func TestMongoStore_ConcurrentReservationsAgree(t *testing.T) {
	s := newStore(t)
	ctx := tenant.Set(context.Background(), "u1")
	task := bson.NewObjectID().Hex()
	require.NoError(t, s.Start(ctx, &tierpredict.Run{TaskID: task, Gen: "g1"}))
	_, err := s.Move(ctx, task, "g1", []string{tierpredict.StateRunning}, tierpredict.StateAccepting, nil)
	require.NoError(t, err)
	ids := make([]string, 8)
	var wg sync.WaitGroup
	for i := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			id, rerr := s.ReserveChild(ctx, task, "g1", "a", bson.NewObjectID().Hex())
			assert.NoError(t, rerr)
			ids[i] = id
		}()
	}
	wg.Wait()
	for _, id := range ids {
		assert.Equal(t, ids[0], id)
	}
}

// The interleaving behind the flaky concurrent case, made deterministic: the
// newer run is started and has swept before the older one is inserted. The
// older one must end superseded, not run beside the newer one.
func TestMongoStore_OlderStartAfterTheNewerOneIsSuperseded(t *testing.T) {
	s := newStore(t)
	ctx := tenant.Set(context.Background(), "u1")
	task := bson.NewObjectID().Hex()
	require.NoError(t, s.Start(ctx, &tierpredict.Run{TaskID: task, Gen: "g5"}))
	require.NoError(t, s.Start(ctx, &tierpredict.Run{TaskID: task, Gen: "g1"}))
	older, err := s.Get(ctx, task, "g1")
	require.NoError(t, err)
	assert.Equal(t, tierpredict.StateSuperseded, older.State)
	newer, err := s.Get(ctx, task, "g5")
	require.NoError(t, err)
	assert.Equal(t, tierpredict.StateRunning, newer.State)
}

// Latest follows the gen order, not the clock: an older run stamped later than
// the newer one (it was inserted after the newer one's Start) is still not the
// latest, and neither is it when the stamps are equal.
func TestMongoStore_LatestIsTheHighestGenWhateverTheStartTimes(t *testing.T) {
	s := newStore(t)
	ctx := tenant.Set(context.Background(), "u1")
	at := time.Now().UTC().Truncate(time.Millisecond)
	for name, times := range map[string][2]time.Time{
		"older run stamped later": {at, at.Add(time.Second)},
		"equal stamps":            {at, at},
	} {
		task := bson.NewObjectID().Hex()
		require.NoError(t, s.Start(ctx, &tierpredict.Run{TaskID: task, Gen: "g5", StartedAt: times[0]}), name)
		require.NoError(t, s.Start(ctx, &tierpredict.Run{TaskID: task, Gen: "g1", StartedAt: times[1]}), name)
		latest, err := s.Latest(ctx, task)
		require.NoError(t, err, name)
		assert.Equal(t, "g5", latest.Gen, name)
		assert.Equal(t, tierpredict.StateRunning, latest.State, name)
	}
}
