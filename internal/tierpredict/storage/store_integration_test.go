//go:build integration

package storage_test

import (
	"context"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/tierpredict"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
)

// The tests take turns on one MongoDB.
func TestMain(m *testing.M) { os.Exit(dockermongo.Main(m)) }

func newStore(t *testing.T) *tierpredict.MongoStore {
	t.Helper()
	s := tierpredict.NewMongoStore(dockermongo.OwnDatabase(t))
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

	// A newer run supersedes one that is being applied too.
	require.NoError(t, s.Start(ctx, &tierpredict.Run{TaskID: "applying", Gen: "g1"}))
	ok, err = s.Move(ctx, "applying", "g1", []string{tierpredict.StateRunning}, tierpredict.StateApplying, nil)
	require.NoError(t, err)
	require.True(t, ok)
	require.NoError(t, s.Start(ctx, &tierpredict.Run{TaskID: "applying", Gen: "g2"}))
	overtaken, err := s.Get(ctx, "applying", "g1")
	require.NoError(t, err)
	assert.Equal(t, tierpredict.StateSuperseded, overtaken.State)

	// A newer run supersedes the proposal.
	require.NoError(t, s.Start(ctx, &tierpredict.Run{TaskID: task, Gen: "g2"}))
	old, err := s.Get(ctx, task, "g1")
	require.NoError(t, err)
	assert.Equal(t, tierpredict.StateSuperseded, old.State)
	latest, err := s.Latest(ctx, task)
	require.NoError(t, err)
	assert.Equal(t, "g2", latest.Gen)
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

// ListProposed spans tenants and returns only proposed runs, each with its
// own tenant, which is what lets the settling pass work in that tenant.
func TestMongoStore_ListProposedSpansTenants(t *testing.T) {
	s := newStore(t)
	for _, tn := range []string{"u1", "u2"} {
		ctx := tenant.Set(context.Background(), tn)
		task := bson.NewObjectID().Hex()
		require.NoError(t, s.Start(ctx, &tierpredict.Run{TaskID: task, Gen: "g1"}))
		_, err := s.Move(ctx, task, "g1", []string{tierpredict.StateRunning}, tierpredict.StateProposed, nil)
		require.NoError(t, err)
	}
	ctx := tenant.Set(context.Background(), "u1")
	require.NoError(t, s.Start(ctx, &tierpredict.Run{TaskID: bson.NewObjectID().Hex(), Gen: "g1"})) // still running

	got, err := s.ListProposed(context.Background())
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.ElementsMatch(t, []string{"u1", "u2"}, []string{got[0].TenantID, got[1].TenantID})
}

// ListSettledUnwritten lists applied runs with parts and no note, whatever the
// model (the proposal came from the predictor): not a proposal, not one
// already looked at.
func TestMongoStore_ListSettledUnwrittenFindsAppliedRunsWithoutANote(t *testing.T) {
	s := newStore(t)
	ctx := tenant.Set(context.Background(), "u1")
	parts := bson.D{{Key: "parts", Value: []tierpredict.Part{{ID: "a", Title: "A", Tier: "fix"}}}}
	mk := func(gen string, extra bson.D) string {
		task := bson.NewObjectID().Hex()
		require.NoError(t, s.Start(ctx, &tierpredict.Run{TaskID: task, Gen: gen}))
		_, err := s.Move(ctx, task, gen, []string{tierpredict.StateRunning}, tierpredict.StateApplied, append(append(bson.D{}, parts...), extra...))
		require.NoError(t, err)
		return task
	}
	old := mk("g1", nil)
	withModel := mk("g2", bson.D{{Key: "model", Value: "claude-haiku-5-5"}})
	mk("g3", bson.D{{Key: "note", Value: "settled by the system"}})

	got, err := s.ListSettledUnwritten(context.Background())
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.ElementsMatch(t, []string{old, withModel}, []string{got[0].TaskID, got[1].TaskID})
}
