package service_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// What bounds the reads of the store is decided here.
func TestService_BoundsOfTheStoreReads(t *testing.T) {
	const day = 24 * time.Hour
	w := newWorld(t)
	w.runners()
	at := noon()
	w.clock = func() time.Time { return at }
	w.on()
	w.set.OnAt = at.Add(-3 * day)

	w.state()
	assert.Equal(t, at.Truncate(day).Add(-30*day), w.runsSince, "runs that ended in the last 30 days still cost")
	assert.Equal(t, at.Truncate(day).Add(-day), w.runsTicks, "ticks since yesterday")

	w.set.CheckedAt, w.set.WokenAt = at, time.Time{} // checked just now, and nothing woke it since
	w.wake()
	assert.Equal(t, at.Add(-2*time.Second), w.dueAfter, "what ran out while the events settled is still due")

	_, err := w.svc.StartOwn(w.ctx, w.project, "event")
	require.NoError(t, err)
	assert.Equal(t, w.set.OnAt, w.stateSince, "nothing is taken from before it was switched on")
}
