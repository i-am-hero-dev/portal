package runnercli

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func unknown(string) Liveness { return HolderUnknown }

// entry is the one entry of the ledger.
func entry(t *testing.T, l *Ledger) Resource {
	t.Helper()
	rs, err := l.List()
	require.NoError(t, err)
	require.Len(t, rs, 1)
	return rs[0]
}

func TestLedger_UnknownBlocks(t *testing.T) {
	c := newClock()
	l := NewLedger(t.TempDir(), c.now)
	require.Error(t, registerErr(l.Register("tempdir", tmpKey, "", "pid:40")), "no owner: not registered at all")
	registered(t, l, "tempdir", tmpKey, "run-1", "pid:41")
	c.add(48 * time.Hour)
	require.NoError(t, l.Reconcile(unknown))

	assert.Equal(t, []string{"pid:41"}, entry(t, l).Unsure)
	assert.Equal(t, "cannot tell whether pid:41 still uses it", kept(new(entry(t, l)), day, c.now()))
	assert.Empty(t, reserve(t, l, tmpID))
}

// An entry without an owner cannot be registered; one that is in the file stays.
func TestLedger_AnOwnerlessEntryStays(t *testing.T) {
	c := newClock()
	l := NewLedger(t.TempDir(), c.now)
	require.NoError(t, l.update(func([]Resource) ([]Resource, bool) {
		return []Resource{{ID: tmpID, Kind: "tempdir", Key: tmpKey, LastUsed: c.now()}}, true
	}))
	c.add(48 * time.Hour)
	require.NoError(t, l.Reconcile(unknown))

	assert.Empty(t, dueIDs(t, l))
	assert.Empty(t, reserve(t, l, tmpID))
	assert.Equal(t, "nobody is known to have made it", kept(new(entry(t, l)), day, c.now()))
}

func TestLedger_AReleaseEndsTheDoubt(t *testing.T) {
	c := newClock()
	l := NewLedger(t.TempDir(), c.now)
	registered(t, l, "tempdir", tmpKey, "run-1", "pid:41")
	require.NoError(t, l.Acquire(tmpID, "pid:42"))
	require.NoError(t, l.Reconcile(unknown))

	require.NoError(t, l.Release(tmpID, "pid:41"))
	assert.Equal(t, []string{"pid:42"}, entry(t, l).Unsure, "the other one is still in doubt")
	c.add(25 * time.Hour)
	assert.Empty(t, dueIDs(t, l))

	require.NoError(t, l.Release(tmpID, "pid:42"))
	assert.Empty(t, entry(t, l).Unsure)
	c.add(25 * time.Hour)
	assert.Equal(t, []string{tmpID}, dueIDs(t, l), "no second Reconcile is needed")
}

func TestLedger_AReleaseDuringTheAsk(t *testing.T) {
	c := newClock()
	l := NewLedger(t.TempDir(), c.now)
	registered(t, l, "tempdir", tmpKey, "run-1", "pid:41")

	require.NoError(t, l.Reconcile(func(h string) Liveness {
		require.NoError(t, l.Release(tmpID, h))
		return HolderUnknown
	}))

	assert.Empty(t, entry(t, l).Unsure)
	c.add(25 * time.Hour)
	assert.Equal(t, []string{tmpID}, dueIDs(t, l))
}

// linkTo is a symlink to dir, as /tmp is one on macOS.
func linkTo(t *testing.T, dir string) string {
	t.Helper()
	link := filepath.Join(t.TempDir(), "via")
	require.NoError(t, os.Symlink(dir, link))
	return link
}

func TestLedger_TheReturnedIDReleases(t *testing.T) {
	c := newClock()
	l := NewLedger(t.TempDir(), c.now)
	given := filepath.Join(linkTo(t, t.TempDir()), "drill")

	id := registered(t, l, "tempdir", given, "run-1", "run-1")
	require.NotEqual(t, ResourceID("tempdir", given), id)
	require.NoError(t, l.Release(id, "run-1"))

	assert.Empty(t, entry(t, l).Holders)
}

// One holder is gone, one cannot be told: only the first one's entry starts its idle time.
func TestLedger_ADeadHolderStartsTheIdleTime(t *testing.T) {
	c := newClock()
	l := NewLedger(t.TempDir(), c.now)
	unsure := registered(t, l, "container", "aaaa", "run-1", "pid:41")
	dead := registered(t, l, "tempdir", tmpKey, "run-1", "pid:42")
	c.add(48 * time.Hour)
	require.NoError(t, l.Reconcile(func(h string) Liveness {
		if h == "pid:42" {
			return HolderDead
		}
		return HolderUnknown
	}))

	assert.Empty(t, dueIDs(t, l), "its idle time starts at the reconcile")
	assert.Empty(t, reserve(t, l, dead))
	rs, err := l.List()
	require.NoError(t, err)
	assert.Empty(t, rs[1].Holders)
	c.add(24 * time.Hour)
	assert.Equal(t, []string{dead}, dueIDs(t, l))
	assert.Empty(t, reserve(t, l, unsure))
}
