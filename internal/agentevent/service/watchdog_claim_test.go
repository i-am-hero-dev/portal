package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// A run died right after writing "sending", before it delivered. The claim is
// held for the lease, then the next sweep takes it over and delivers once; a
// later sweep does not push again.
func TestWatchdog_SendingClaimOfADeadRunIsTakenOver(t *testing.T) {
	p := newPending(t)
	ep := p.st.stalls[0]
	_, won, err := p.st.ClaimNotify(context.Background(), ep.ID, p.now, model.NotifyLease) // the dead run, then nothing
	require.NoError(t, err)
	require.True(t, won)
	p.push.devices = 1

	p.now = p.now.Add(model.NotifyLease - time.Minute)
	_, err = p.wd.Sweep(context.Background())
	require.NoError(t, err)
	assert.Empty(t, p.push.sent, "the claim is still fresh: that run may be alive")

	p.now = p.now.Add(2 * time.Minute) // past the lease
	_, err = p.wd.Sweep(context.Background())
	require.NoError(t, err)
	assert.Len(t, p.push.sent, 1, "taken over and delivered")
	assert.Equal(t, model.NotifySent, ep.Notify)

	p.now = p.now.Add(time.Hour)
	_, err = p.wd.Sweep(context.Background())
	require.NoError(t, err)
	assert.Len(t, p.push.sent, 1, "never again once sent")
}

// A closed episode is never claimed: closing one while a claim is about to be
// taken means no push.
func TestWatchdog_ClosedEpisodeIsNotClaimedOrPushed(t *testing.T) {
	p := newPending(t)
	ep := p.st.stalls[0]
	require.NoError(t, p.st.CloseStall(context.Background(), ep.ID, p.now, whyOver))
	_, ok, err := p.st.ClaimNotify(context.Background(), ep.ID, p.now, model.NotifyLease)
	require.NoError(t, err)
	assert.False(t, ok)
	p.push.devices = 1
	p.now = p.now.Add(time.Minute)
	_, err = p.wd.Sweep(context.Background())
	require.NoError(t, err)
	assert.Empty(t, p.push.sent)
}

// An old worker whose claim went stale and was taken over can neither mark the
// episode sent nor release the newer worker's claim.
func TestStallClaim_OldWorkerCannotTouchANewerLease(t *testing.T) {
	p := newPending(t)
	ctx := context.Background()
	ep := p.st.stalls[0]
	oldTok, ok, err := p.st.ClaimNotify(ctx, ep.ID, p.now, model.NotifyLease)
	require.NoError(t, err)
	require.True(t, ok)
	later := p.now.Add(model.NotifyLease + time.Minute)
	newTok, ok, err := p.st.ClaimNotify(ctx, ep.ID, later, model.NotifyLease)
	require.NoError(t, err)
	require.True(t, ok, "the stale claim is taken over")

	require.NoError(t, p.st.ReleaseNotify(ctx, ep.ID, oldTok))
	assert.Equal(t, model.NotifySending, ep.Notify, "the old worker's release does nothing")
	owned, err := p.st.MarkNotified(ctx, ep.ID, oldTok)
	require.NoError(t, err)
	assert.False(t, owned)
	assert.Equal(t, newTok, ep.NotifyToken)
	owned, err = p.st.BeginDelivery(ctx, ep.ID, oldTok)
	require.NoError(t, err)
	assert.False(t, owned, "a worker that lost its lease may not push")
	owned, err = p.st.BeginDelivery(ctx, ep.ID, newTok)
	require.NoError(t, err)
	assert.True(t, owned)
	owned, err = p.st.MarkNotified(ctx, ep.ID, newTok)
	require.NoError(t, err)
	assert.True(t, owned)
	assert.Equal(t, model.NotifySent, ep.Notify)
}

// A "sending" claim written before leases existed has no notifyAt: it counts
// as stale and is recovered.
func TestWatchdog_LegacySendingWithoutTimestampIsRecovered(t *testing.T) {
	p := newPending(t)
	ep := p.st.stalls[0]
	ep.Notify, ep.NotifyAt, ep.NotifyToken = model.NotifySending, nil, bson.ObjectID{}
	p.push.devices = 1
	p.now = p.now.Add(time.Minute)
	_, err := p.wd.Sweep(context.Background())
	require.NoError(t, err)
	assert.Len(t, p.push.sent, 1)
	assert.Equal(t, model.NotifySent, ep.Notify)
}

// The state changes between the first look and the claim: the task goes to
// another session. The check that counts runs after the claim, so no push goes
// out about the old holder, the episode closes with the reason and the lease
// is dropped.
func TestWatchdog_ClaimChangingDuringTheClaimMeansNoPush(t *testing.T) {
	p := newPending(t)
	p.push.devices = 1
	p.st.afterClaim = func() { p.holds[*p.sess.TaskID] = taskmodel.Hold{ClaimActor: "tok#s2"} }
	sent, err := p.wd.notifyPending(context.Background(), p.now)
	require.NoError(t, err)
	assert.Zero(t, sent)
	assert.Empty(t, p.push.sent)
	assert.Equal(t, whyNoClaim, p.st.stalls[0].ClosedWhy)
	assert.Empty(t, p.st.stalls[0].Notify, "the lease is given back")
}
