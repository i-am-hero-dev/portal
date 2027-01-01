package runnercli

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// tree is a ledger over a real folder.
type tree struct {
	*Ledger
	t    *testing.T
	c    *clock
	root string
}

func newTree(t *testing.T) *tree {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	c := newClock()
	return &tree{Ledger: NewLedger(t.TempDir(), c.now), t: t, c: c, root: root}
}

func (r *tree) id(path string) string { return ResourceID("tempdir", filepath.Join(r.root, path)) }

func (r *tree) held(path string) string {
	r.t.Helper()
	require.NoError(r.t, os.MkdirAll(filepath.Join(r.root, path), 0o700))
	registered(r.t, r.Ledger, "tempdir", filepath.Join(r.root, path), "run-1", "run-1")
	return r.id(path)
}

func (r *tree) idle(path string) string {
	r.t.Helper()
	id := r.held(path)
	require.NoError(r.t, r.Release(id, "run-1"))
	return id
}

// put changes the stored entry, for states that no call can make.
func (r *tree) put(id string, change func(*Resource)) {
	r.t.Helper()
	require.NoError(r.t, r.update(func(rs []Resource) ([]Resource, bool) {
		change(&rs[find(rs, id)])
		return rs, true
	}))
}

func TestLedger_AReservationCoversTheTree(t *testing.T) {
	r := newTree(t)
	child := r.idle("a/x")
	r.c.add(day)
	parent := r.idle("a")
	r.put(parent, func(p *Resource) { p.LastUsed = p.LastUsed.Add(-day) })
	token := reserve(t, r.Ledger, child)
	require.NotEmpty(t, token)
	require.ErrorIs(t, r.Acquire(parent, "run-2"), ErrReserved, "the child is being removed")
	require.ErrorIs(t, registerErr(r.Register("tempdir", filepath.Join(r.root, "a"), "run-2", "run-2")), ErrReserved)
	require.ErrorIs(t, registerErr(r.Register("worktree", filepath.Join(r.root, "a/x"), "run-2", "run-2")), ErrReserved)
	registered(t, r.Ledger, "tempdir", filepath.Join(r.root, "a-other"), "run-2", "run-2") // "only a like name"
	require.NoError(t, r.Removed(child, token))

	require.NotEmpty(t, reserve(t, r.Ledger, parent))
	require.ErrorIs(t, registerErr(r.Register("tempdir", filepath.Join(r.root, "a/x"), "run-2", "run-2")), ErrReserved, "a new child")
	r.put(r.id("a-other"), func(o *Resource) { o.Key = filepath.Join(r.root, "a/old") })
	require.ErrorIs(t, r.Acquire(r.id("a-other"), "run-3"), ErrReserved, "a child that is there")
}

func TestLedger_TheInsideGoesFirst(t *testing.T) {
	for name, change := range map[string]func(*Resource){
		"just released": func(c *Resource) { c.LastUsed = c.LastUsed.Add(2 * day) },
		"ownerless":     func(c *Resource) { c.Creator = "" },
		"blocked":       func(c *Resource) { c.Blocked = "removal failed: busy" },
		"unsure":        func(c *Resource) { c.Unsure = []string{"pid:7"} },
		"idle too":      func(*Resource) {},
	} {
		t.Run(name, func(t *testing.T) {
			r := newTree(t)
			parent, child := r.idle("a"), r.idle("a/b/x")
			r.put(child, change)
			r.c.add(2 * day)
			assert.Empty(t, reserve(t, r.Ledger, parent))
			if name != "idle too" {
				assert.Empty(t, dueIDs(t, r.Ledger))
				return
			}
			assert.Equal(t, []string{child}, dueIDs(t, r.Ledger))
			require.NoError(t, r.Removed(child, reserve(t, r.Ledger, child)))
			assert.NotEmpty(t, reserve(t, r.Ledger, parent), "then the parent")
		})
	}
}

func TestLedger_WhatIsAroundItCounts(t *testing.T) {
	r := newTree(t)
	child := r.idle("a/x")
	r.c.add(2 * day)
	parent := r.held("a")
	assert.Empty(t, reserve(t, r.Ledger, child), "the parent is in use")
	require.NoError(t, r.Release(parent, "run-1"))
	r.c.add(day - time.Minute)
	assert.Empty(t, reserve(t, r.Ledger, child), "it was until a moment ago")
	r.c.add(time.Minute)
	r.put(parent, func(p *Resource) { p.Blocked = "removal failed: busy" })
	assert.Empty(t, reserve(t, r.Ledger, child), "a person has to look at it")
	r.put(parent, func(p *Resource) { p.Blocked = "" })
	assert.NotEmpty(t, reserve(t, r.Ledger, child))
}

func TestLedger_AcquireNeedsAHolder(t *testing.T) {
	r := newTree(t)
	id := r.idle("a")
	r.c.add(day)
	require.Error(t, r.Acquire(id, ""))
	assert.NotEmpty(t, reserve(t, r.Ledger, id), "nothing was written")
}

func TestLedger_OnePlaceOneEntry(t *testing.T) {
	r := newTree(t)
	upper := r.idle("Cache/x")
	_, err := r.Register("worktree", filepath.Join(r.root, "Cache/x"), "run-2", "run-2")
	require.ErrorIs(t, err, ErrPlaceTaken)
	require.ErrorContains(t, err, upper, "it names the entry to use")

	lower := filepath.Join(r.root, "cache")
	if _, err = os.Lstat(lower); os.IsNotExist(err) { // this volume tells the two apart
		r.held("cache/x")
		r.c.add(day)
		assert.Equal(t, []string{upper}, dueIDs(t, r.Ledger))
		return
	}
	require.ErrorIs(t, registerErr(r.Register("tempdir", filepath.Join(lower, "x"), "run-2", "run-2")), ErrPlaceTaken)
	registered(t, r.Ledger, "tempdir", lower, "run-2", "run-2") // "the folder around it, spelled another way"
	r.c.add(day)
	assert.Empty(t, reserve(t, r.Ledger, upper), "it is in use")
}

// The answer of the file system decides; without one, a like name is the same place.
func TestPlaces(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{"one/in", "two"} {
		require.NoError(t, os.MkdirAll(filepath.Join(root, dir), 0o700))
	}
	at := func(p string) string { return filepath.Join(root, p) }
	for _, c := range []struct {
		a, b string
		want overlap
	}{
		{at("one"), at("one"), samePlace},
		{at("one"), at("two"), placesApart},
		{at("one"), at("one/in"), holdsSecond},
		{at("one/in/deep"), at("one"), liesInSecond},
		{at("on"), at("one/in"), placesApart},
		{at("one"), at("one-more"), placesApart},
		{at("gone"), at("GONE"), samePlace},
		{at("GONE"), at("gone/in"), holdsSecond},
		{at("gone"), at("one"), placesApart},
		{"/", at("one"), placesApart},
		{"3f2a", "3f2a", placesApart},
		{"3f2a", at("one"), placesApart},
	} {
		assert.Equal(t, c.want, lookups{}.of(c.a, c.b), "%s and %s", c.a, c.b)
	}
}

func TestLedger_ALinkIsNotRegistered(t *testing.T) {
	r := newTree(t)
	real := r.idle("real")
	link := filepath.Join(r.root, "l")
	require.NoError(t, os.Symlink(filepath.Join(r.root, "real"), link))
	require.ErrorContains(t, registerErr(r.Register("tempdir", link, "run-2", "run-2")), "is a symlink")
	r.c.add(day)
	assert.Equal(t, []string{real}, dueIDs(t, r.Ledger), "no entry for the link")
}

func TestSafePath_ASwappedFolder(t *testing.T) {
	r := newTree(t)
	idle, held := r.idle("a/x"), r.held("b/x")
	r.c.add(day)
	key := filepath.Join(r.root, "a/x")
	require.NoError(t, SafePath(key, r.root))
	require.NoError(t, os.Rename(filepath.Join(r.root, "a"), filepath.Join(r.root, "old")))
	require.NoError(t, os.Symlink(filepath.Join(r.root, "b"), filepath.Join(r.root, "a")))
	require.ErrorContains(t, SafePath(key, r.root), "through a link", "it is %s now", held)
	assert.Empty(t, reserve(t, r.Ledger, idle), "the place is in use by another entry")
	link := filepath.Join(t.TempDir(), "root")
	require.NoError(t, os.Symlink(r.root, link))
	require.NoError(t, SafePath(filepath.Join(r.root, "b/x"), link), "the root may be a link")
}
