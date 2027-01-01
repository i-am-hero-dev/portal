//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/model"
)

// A closed episode cannot be claimed, a "sending" row written before leases
// existed (no notifyAt, no token) is recovered, and the pending list holds only
// episodes that need a push, oldest first, however many sent ones are open.
func TestStallStorage_PendingClosedLegacyAndStarvation(t *testing.T) {
	st, ses := stallDB(t, "test_stalls_pending")
	ctx := context.Background()
	at := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	ep := func(sess string, detected time.Time) *model.Stall {
		return &model.Stall{TenantID: "acme", SessionID: sess, TaskID: bson.NewObjectID(), TaskKey: "DEMO-1", LastEventAt: at, DetectedAt: detected}
	}

	closed := ep("closed", at)
	_, err := st.OpenStall(ctx, closed)
	require.NoError(t, err)
	require.NoError(t, st.CloseStall(ctx, closed.ID, at, "x"))
	racing := &model.Stall{TenantID: "acme", SessionID: "racing", TaskID: bson.NewObjectID(), TaskKey: "DEMO-1", LastEventAt: at, DetectedAt: at}
	_, err = st.OpenStall(ctx, racing)
	require.NoError(t, err)
	racingTok, won, err := st.ClaimNotify(ctx, racing.ID, at, model.NotifyLease)
	require.NoError(t, err)
	require.True(t, won)
	require.NoError(t, st.CloseStall(ctx, racing.ID, at, "over"))
	owned, err := st.BeginDelivery(ctx, racing.ID, racingTok)
	require.NoError(t, err)
	assert.False(t, owned, "closed after the claim: no push")

	_, won, err = st.ClaimNotify(ctx, closed.ID, at.Add(time.Hour), model.NotifyLease)
	require.NoError(t, err)
	assert.False(t, won, "closing an episode means no push")

	legacy := ep("legacy", at.Add(time.Minute))
	_, err = st.OpenStall(ctx, legacy)
	require.NoError(t, err)
	_, err = ses.Collection("agent_stalls").UpdateOne(ctx, bson.D{{Key: "_id", Value: legacy.ID}}, bson.D{{Key: "$set", Value: bson.D{{Key: "notify", Value: "sending"}}}})
	require.NoError(t, err)

	pend := ep("pending", at.Add(2*time.Minute))
	_, err = st.OpenStall(ctx, pend)
	require.NoError(t, err)

	var docs []any
	for i := 0; i < 600; i++ {
		d := ep("sent-"+bson.NewObjectID().Hex(), at.Add(time.Hour))
		d.ID = bson.NewObjectID()
		d.Notify = model.NotifySent
		docs = append(docs, d)
	}
	_, err = ses.Collection("agent_stalls").InsertMany(ctx, docs)
	require.NoError(t, err)

	got, err := st.PendingStalls(ctx, at.Add(time.Hour), model.NotifyLease, 500)
	require.NoError(t, err)
	require.Len(t, got, 2, "the sent ones and the closed one are not pending")
	assert.Equal(t, "legacy", got[0].SessionID, "oldest first, and the legacy sending row counts as stale")
	assert.Equal(t, "pending", got[1].SessionID)

	_, won, err = st.ClaimNotify(ctx, legacy.ID, at.Add(time.Hour), model.NotifyLease)
	require.NoError(t, err)
	assert.True(t, won, "the legacy row is taken over")

	// A fresh sending claim is not pending.
	got, err = st.PendingStalls(ctx, at.Add(time.Hour), model.NotifyLease, 500)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "pending", got[0].SessionID)
}

// A failed push backs the episode off: it leaves the pending list until its
// nextTryAt, a newer pending episode is listed before it, attempts count up,
// and only the claim holding the token can do it. OpenStalls pages by id.
func TestStallStorage_RetryBackoffOrdersAndPages(t *testing.T) {
	st, _ := stallDB(t, "test_stalls_backoff")
	ctx := context.Background()
	at := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	mk := func(sess string, detected time.Time) *model.Stall {
		e := &model.Stall{TenantID: "acme", SessionID: sess, TaskID: bson.NewObjectID(), TaskKey: "DEMO-1", LastEventAt: at, DetectedAt: detected}
		_, err := st.OpenStall(ctx, e)
		require.NoError(t, err)
		return e
	}
	old := mk("old", at)
	newer := mk("newer", at.Add(time.Hour))

	tok, won, err := st.ClaimNotify(ctx, old.ID, at.Add(2*time.Hour), model.NotifyLease)
	require.NoError(t, err)
	require.True(t, won)
	require.NoError(t, st.RetryNotify(ctx, old.ID, bson.NewObjectID(), at.Add(9*time.Hour)))
	got, err := st.PendingStalls(ctx, at.Add(2*time.Hour), model.NotifyLease, 10)
	require.NoError(t, err)
	assert.Len(t, got, 1, "a wrong token changes nothing: the claim still stands")
	owned, err := st.BeginDelivery(ctx, old.ID, tok)
	require.NoError(t, err)
	require.True(t, owned)
	require.NoError(t, st.RetryNotify(ctx, old.ID, tok, at.Add(3*time.Hour)), "a push that reached nobody is given back")

	now := at.Add(2*time.Hour + time.Minute)
	got, err = st.PendingStalls(ctx, now, model.NotifyLease, 10)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "newer", got[0].SessionID, "the backed-off episode waits")
	_, won, err = st.ClaimNotify(ctx, old.ID, now, model.NotifyLease)
	require.NoError(t, err)
	assert.False(t, won, "and cannot be claimed before its time")

	got, err = st.PendingStalls(ctx, at.Add(4*time.Hour), model.NotifyLease, 10)
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.Equal(t, "newer", got[0].SessionID, "never-tried first, then by nextTryAt")
	assert.Equal(t, "old", got[1].SessionID)
	assert.Equal(t, 1, got[1].Attempts)

	page, err := st.OpenStalls(ctx, bson.ObjectID{}, 1)
	require.NoError(t, err)
	require.Len(t, page, 1)
	rest, err := st.OpenStalls(ctx, page[0].ID, 10)
	require.NoError(t, err)
	require.Len(t, rest, 1)
	assert.NotEqual(t, page[0].ID, rest[0].ID)
	_ = newer
}
