package runnercli

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A cleaner killed between the removal and Removed: its reservation is given back once it
// is known to be gone, and the entry stays blocked for a person, never removed again.
func TestLedger_StoppedHalfway(t *testing.T) {
	c := newClock()
	l := NewLedger(t.TempDir(), c.now)
	registered(t, l, "tempdir", tmpKey, "run-1", "run-1")
	require.NoError(t, l.Release(tmpID, "run-1"))
	c.add(25 * time.Hour)
	token := reserve(t, l, tmpID)
	require.NotEmpty(t, token)
	require.NoError(t, l.Reconcile(func(string) Liveness { return HolderUnknown }))
	require.ErrorIs(t, l.Acquire(tmpID, "run-2"), ErrReserved, "a cleaner that may live keeps it")
	require.NoError(t, l.Reconcile(func(h string) Liveness {
		if h == cleaner {
			return HolderDead
		}
		return HolderAlive
	}))
	registered(t, l, "tempdir", tmpKey, "run-2", "run-2") // "the path can be used again"
	require.ErrorIs(t, l.Removed(tmpID, token), ErrNotReserved, "a late Removed of the dead cleaner")
	require.NoError(t, l.Release(tmpID, "run-2"))
	c.add(25 * time.Hour)
	assert.Empty(t, dueIDs(t, l))
	rs, err := l.List()
	require.NoError(t, err)
	assert.Contains(t, rs[0].Blocked, "stopped halfway")
}

// The reason of a failed removal stays whatever Reconcile learns about holders later.
func TestLedger_AFailureOutlivesReconcile(t *testing.T) {
	c := newClock()
	l := NewLedger(t.TempDir(), c.now)
	registered(t, l, "tempdir", tmpKey, "run-1", "run-1")
	require.NoError(t, l.Release(tmpID, "run-1"))
	c.add(25 * time.Hour)
	require.NoError(t, l.Unreserve(tmpID, reserve(t, l, tmpID), "busy"))
	require.NoError(t, l.Acquire(tmpID, "run-2"))
	require.NoError(t, l.Reconcile(func(string) Liveness { return HolderUnknown }))
	require.NoError(t, l.Reconcile(func(string) Liveness { return HolderDead }))
	c.add(25 * time.Hour)
	assert.Empty(t, dueIDs(t, l))
	rs, err := l.List()
	require.NoError(t, err)
	assert.Equal(t, "removal failed: busy", rs[0].Blocked)
	assert.Empty(t, rs[0].Unsure, "its own reason is cleared once the holder is told")
}
