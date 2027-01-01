package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/agentevent/model"
)

// An owner with no device is not "notified": the episode stays pending and the
// push goes out on the first sweep after a device appears, once.
func TestWatchdog_NoDeviceKeepsTheEpisodePending(t *testing.T) {
	now := t0
	st := &fakeStalls{sessions: []model.Session{holder(20 * time.Minute)}}
	push := &recordingPush{}
	wd := newTestWatchdog(t, st, push, &now)
	for range 3 {
		_, err := wd.Sweep(context.Background())
		require.NoError(t, err)
		now = now.Add(time.Hour) // past the backoff of the failed attempt
	}
	assert.Empty(t, push.sent)
	assert.Equal(t, 3, push.calls, "retried on every sweep once its backoff passed, while nobody can be reached")

	push.devices = 2
	for range 3 {
		_, err := wd.Sweep(context.Background())
		require.NoError(t, err)
		now = now.Add(time.Hour)
	}
	assert.Len(t, push.sent, 1, "one delivered push for the episode")
	assert.Equal(t, 4, push.calls, "no more attempts once it was delivered")
}

// Every device refusing the push is the same as none: retried later.
func TestWatchdog_AllDevicesFailingRetries(t *testing.T) {
	now := t0
	st := &fakeStalls{sessions: []model.Session{holder(20 * time.Minute)}}
	push := &recordingPush{devices: 2, down: 2}
	wd := newTestWatchdog(t, st, push, &now)
	_, err := wd.Sweep(context.Background())
	require.NoError(t, err)
	assert.Empty(t, push.sent)

	push.down = 0
	now = now.Add(time.Hour)
	_, err = wd.Sweep(context.Background())
	require.NoError(t, err)
	assert.Len(t, push.sent, 1)
}

// One device taking it is enough: the other's failure does not make the
// first one get the push again.
func TestWatchdog_MixedOutcomeIsSentOnce(t *testing.T) {
	now := t0
	st := &fakeStalls{sessions: []model.Session{holder(20 * time.Minute)}}
	push := &recordingPush{devices: 2, down: 1}
	wd := newTestWatchdog(t, st, push, &now)
	for range 3 {
		_, err := wd.Sweep(context.Background())
		require.NoError(t, err)
	}
	assert.Equal(t, 1, push.calls)
	assert.Len(t, push.sent, 1)
}
