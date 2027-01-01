//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentevent/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
)

// An episode is unique per (tenant, session, last event): a rerun finds it,
// one push claim wins once, and closing is final.
func TestStallStorage_EpisodeIsUniqueClaimedOnceAndCloses(t *testing.T) {
	c, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Stop() })
	ses := c.Session("test_stalls")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	ctx := context.Background()
	st := storage.NewStallStorage(ses)
	require.NoError(t, st.EnsureIndexes(ctx))

	at := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	ep := func() *model.Stall {
		return &model.Stall{TenantID: "acme", SessionID: "s1", TaskID: bson.NewObjectID(), TaskKey: "DEMO-1", LastEventAt: at, DetectedAt: at}
	}
	first := ep()
	created, err := st.OpenStall(ctx, first)
	require.NoError(t, err)
	assert.True(t, created)
	created, err = st.OpenStall(ctx, ep())
	require.NoError(t, err)
	assert.False(t, created, "the same episode is not added twice")

	lease := model.NotifyLease
	tok1, won, err := st.ClaimNotify(ctx, first.ID, at, lease)
	require.NoError(t, err)
	assert.True(t, won)
	_, won, err = st.ClaimNotify(ctx, first.ID, at.Add(time.Second), lease)
	require.NoError(t, err)
	assert.False(t, won, "a second run cannot take a fresh claim")
	require.NoError(t, st.ReleaseNotify(ctx, first.ID, tok1))
	tok2, won, err := st.ClaimNotify(ctx, first.ID, at, lease)
	require.NoError(t, err)
	assert.True(t, won, "a released claim can be taken again")
	// The run holding it died: after the lease exactly one run takes it over.
	tok3, won, err := st.ClaimNotify(ctx, first.ID, at.Add(lease+time.Second), lease)
	require.NoError(t, err)
	assert.True(t, won, "a stale sending claim is taken over")
	_, won, err = st.ClaimNotify(ctx, first.ID, at.Add(lease+2*time.Second), lease)
	require.NoError(t, err)
	assert.False(t, won, "and the takeover is fresh again")

	// The old worker lost its lease: it can neither release nor mark the newer claim.
	require.NoError(t, st.ReleaseNotify(ctx, first.ID, tok2))
	owned, err := st.MarkNotified(ctx, first.ID, tok2)
	require.NoError(t, err)
	assert.False(t, owned)
	owned, err = st.BeginDelivery(ctx, first.ID, tok2)
	require.NoError(t, err)
	assert.False(t, owned, "nor begin a push")
	owned, err = st.BeginDelivery(ctx, first.ID, tok3)
	require.NoError(t, err)
	assert.True(t, owned)
	_, won, err = st.ClaimNotify(ctx, first.ID, at.Add(24*time.Hour), lease)
	require.NoError(t, err)
	assert.False(t, won, "a push under way is never taken over, however old")
	late, err := st.PendingStalls(ctx, at.Add(24*time.Hour), lease, 10)
	require.NoError(t, err)
	assert.Empty(t, late)
	owned, err = st.MarkNotified(ctx, first.ID, tok3)
	require.NoError(t, err)
	assert.True(t, owned, "the claim that still holds the lease can mark it sent")
	_, won, err = st.ClaimNotify(ctx, first.ID, at.Add(24*time.Hour), lease)
	require.NoError(t, err)
	assert.False(t, won, "a sent episode is never claimed again")

	open, err := st.OpenStallsOf(ctx, "acme")
	require.NoError(t, err)
	assert.Len(t, open, 1)
	require.NoError(t, st.CloseStall(ctx, first.ID, at.Add(time.Minute), "the session no longer holds the task's claim"))
	open, err = st.OpenStalls(ctx, bson.ObjectID{}, 10)
	require.NoError(t, err)
	assert.Empty(t, open)

	_, err = st.SessionOf(ctx, "acme", "nope")
	assert.ErrorIs(t, err, agentevent.ErrSessionNotFound)
}

// SilentHolders returns only sessions that hold a task with an open turn and
// have been silent for a while, across tenants.
func TestStallStorage_SilentHoldersFilter(t *testing.T) {
	c, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Stop() })
	ses := c.Session("test_stalls_silent")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	ctx := context.Background()
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	id := bson.NewObjectID()
	ended := now
	sessions := []model.Session{
		{TenantID: "a", SessionID: "silent", TaskID: &id, LastEventAt: now.Add(-20 * time.Minute)},
		{TenantID: "b", SessionID: "silent-other-tenant", TaskID: &id, LastEventAt: now.Add(-20 * time.Minute)},
		{TenantID: "a", SessionID: "fresh", TaskID: &id, LastEventAt: now.Add(-time.Minute)},
		{TenantID: "a", SessionID: "no-task", LastEventAt: now.Add(-20 * time.Minute)},
		{TenantID: "a", SessionID: "turn-ended", TaskID: &id, EndedAt: &ended, LastEventAt: now.Add(-20 * time.Minute)},
		{TenantID: "a", SessionID: "closed", TaskID: &id, Closed: true, LastEventAt: now.Add(-20 * time.Minute)},
		{TenantID: "a", SessionID: "abandoned", TaskID: &id, LastEventAt: now.Add(-48 * time.Hour)},
	}
	for i := range sessions {
		_, ierr := ses.Collection("agent_sessions").InsertOne(ctx, &sessions[i])
		require.NoError(t, ierr)
	}
	got, err := storage.NewStallStorage(ses).SilentHolders(ctx, now.Add(-5*time.Minute), now.Add(-24*time.Hour), 10)
	require.NoError(t, err)
	ids := make([]string, 0, len(got))
	for _, s := range got {
		ids = append(ids, s.SessionID)
	}
	assert.ElementsMatch(t, []string{"silent", "silent-other-tenant"}, ids)
}
