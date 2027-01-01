//go:build integration

package storage_test

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentevent/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
)

// A machine that slept comes back and its session is as silent as before: the same
// episode opens again, for one caller. Any other end is final.
func TestStallStorage_AMachineThatComesBackOpensItsEpisodeAgain(t *testing.T) {
	c, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Stop() })
	ses := c.Session("test_stall_reopen")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	ctx := context.Background()
	st := storage.NewStallStorage(ses)
	require.NoError(t, st.EnsureIndexes(ctx))
	at := time.Date(2026, 12, 29, 3, 54, 0, 0, time.UTC)
	task := bson.NewObjectID()
	ep := func(found time.Time) *model.Stall {
		return &model.Stall{TenantID: "acme", SessionID: "s1", TaskID: task, TaskKey: "DEMO-1", LastEventAt: at.Add(-20 * time.Minute), DetectedAt: found}
	}
	first := ep(at)
	created, err := st.OpenStall(ctx, first)
	require.NoError(t, err)
	require.True(t, created)
	tok, won, err := st.ClaimNotify(ctx, first.ID, at, model.NotifyLease)
	require.NoError(t, err)
	require.True(t, won)
	_, err = st.BeginDelivery(ctx, first.ID, tok)
	require.NoError(t, err)
	_, err = st.MarkNotified(ctx, first.ID, tok)
	require.NoError(t, err)

	require.NoError(t, st.CloseStall(ctx, first.ID, at.Add(time.Minute), model.StallMachineGone))
	var opened atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			again, oerr := st.OpenStall(ctx, ep(at.Add(15*time.Minute)))
			assert.NoError(t, oerr)
			if again {
				opened.Add(1)
			}
		})
	}
	wg.Wait()
	assert.Equal(t, int32(1), opened.Load(), "one of the sweeps opened it")
	open, err := st.OpenStallsOf(ctx, "acme")
	require.NoError(t, err)
	require.Len(t, open, 1)
	assert.Equal(t, first.ID, open[0].ID)
	assert.True(t, open[0].DetectedAt.Equal(at), "when it was found first")
	require.NotNil(t, open[0].ReopenedAt)
	assert.True(t, open[0].ReopenedAt.Equal(at.Add(15*time.Minute)), "and when it was opened again")
	assert.Empty(t, open[0].ClosedWhy)
	pending, err := st.PendingStalls(ctx, at.Add(24*time.Hour), model.NotifyLease, 10)
	require.NoError(t, err)
	assert.Empty(t, pending, "the owner was told already")

	for _, why := range []string{"", "waiting for the owner"} {
		require.NoError(t, st.CloseStall(ctx, first.ID, at.Add(20*time.Minute), why))
		created, err = st.OpenStall(ctx, ep(at.Add(30*time.Minute)))
		require.NoError(t, err)
		assert.False(t, created, "closed with %q", why)
		_, err = ses.Collection("agent_stalls").UpdateByID(ctx, first.ID, bson.M{"$unset": bson.M{"closedAt": "", "closedWhy": ""}})
		require.NoError(t, err)
	}
}
