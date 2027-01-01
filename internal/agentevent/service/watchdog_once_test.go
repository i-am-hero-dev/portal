package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/agentevent/model"
)

// sweepLater runs sweeps long after every lease and backoff has passed.
func (p *pendingEpisode) sweepLater(t *testing.T) {
	t.Helper()
	for range 3 {
		p.now = p.now.Add(2 * time.Hour)
		p.seen["acme"]["laptop"] = p.now
		_, err := p.wd.Sweep(context.Background())
		require.NoError(t, err)
	}
}

// The push went out but storing "sent" failed: the owner has the notification,
// so no later sweep sends the episode again.
func TestWatchdog_DeliveredButNotMarkedIsNotPushedAgain(t *testing.T) {
	p := newPending(t)
	p.push.devices = 1
	p.st.markErr = errors.New("mongo is away")
	_, err := p.wd.Sweep(context.Background())
	require.NoError(t, err)
	require.Len(t, p.push.sent, 1)
	assert.Equal(t, model.NotifyDelivering, p.st.stalls[0].Notify)

	p.st.markErr = nil
	p.sweepLater(t)
	assert.Len(t, p.push.sent, 1, "one notification for the episode")
	assert.Len(t, p.st.open(), 1, "and it stays on the Sessions page")
}

// The run died with the push under way.
func TestWatchdog_RunDiedDuringThePushIsNotPushedAgain(t *testing.T) {
	p := newPending(t)
	p.push.devices = 1
	p.push.during = func() { panic("the process died") }
	assert.Panics(t, func() { _, _ = p.wd.Sweep(context.Background()) })
	calls := p.push.calls
	p.push.during = nil
	p.sweepLater(t)
	assert.Equal(t, calls, p.push.calls)
}

// The push service got the request and never answered: the device may show it.
func TestWatchdog_UnansweredPushIsNotRepeated(t *testing.T) {
	p := newPending(t)
	p.push.devices, p.push.down, p.push.unknown = 1, 1, 1
	_, err := p.wd.Sweep(context.Background())
	require.NoError(t, err)
	calls := p.push.calls
	p.push.down, p.push.unknown = 0, 0
	p.sweepLater(t)
	assert.Equal(t, calls, p.push.calls)
	assert.Equal(t, model.NotifySent, p.st.stalls[0].Notify)
}

// A slow run whose claim was taken over while it checked the state does not
// push: only the run that holds the claim does.
func TestWatchdog_LostClaimMeansNoPush(t *testing.T) {
	p := newPending(t)
	p.push.devices = 1
	p.st.afterClaim = func() { p.st.stalls[0].NotifyToken = p.st.stalls[0].ID }
	calls := p.push.calls
	sent, err := p.wd.notifyPending(context.Background(), p.now)
	require.NoError(t, err)
	assert.Zero(t, sent)
	assert.Equal(t, calls, p.push.calls)
	assert.Equal(t, model.NotifySending, p.st.stalls[0].Notify, "the newer claim is left alone")
}

// The mark before the push failed to answer although it was stored: nothing
// was pushed, so the episode is given back and told once later.
func TestWatchdog_FailedDeliveryMarkIsRetried(t *testing.T) {
	p := newPending(t)
	p.push.devices = 1
	p.st.beginErr = errors.New("mongo is away")
	_, err := p.wd.Sweep(context.Background())
	require.Error(t, err)
	assert.Empty(t, p.push.sent)
	p.st.beginErr = nil
	p.sweepLater(t)
	assert.Len(t, p.push.sent, 1)
}

// The sweep is cancelled during a push that reached nobody: the claim is still
// given back, so the owner is told later.
func TestWatchdog_CancelledDuringAFailedPushIsRetried(t *testing.T) {
	p := newPending(t)
	p.push.devices, p.push.down = 1, 1
	ctx, cancel := context.WithCancel(context.Background())
	p.push.during = cancel
	_, err := p.wd.Sweep(ctx)
	require.NoError(t, err)
	p.push.during, p.push.down = nil, 0
	p.sweepLater(t)
	assert.Len(t, p.push.sent, 1)
}

func TestStall_Told(t *testing.T) {
	fresh, old := t0, t0.Add(-model.NotifyLease-time.Second)
	assert.True(t, (&model.Stall{Notify: model.NotifySent}).Told(t0))
	assert.False(t, (&model.Stall{Notify: model.NotifySending, NotifyAt: &old}).Told(t0))
	assert.False(t, (&model.Stall{Notify: model.NotifyDelivering, NotifyAt: &fresh}).Told(t0))
	assert.True(t, (&model.Stall{Notify: model.NotifyDelivering, NotifyAt: &old}).Told(t0))
}
