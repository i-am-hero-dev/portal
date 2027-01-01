package runnercli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var errProbe = errors.New("probe")

// Not known which builds run: nothing goes, and no more folders are made.
func TestGoCacheFolders_NoListOfBuilds(t *testing.T) {
	t.Parallel()
	r := newCacheRig(t)
	entry := r.write(r.was, 13*gb, 0)
	r.step(0)
	r.write(r.current(), 13*gb, 0)
	at, list := r.current(), r.users.list
	r.users.list = func(context.Context) (string, error) { return "", errProbe }
	_, err := r.look(t.Context(), 0, r.now.Add(time.Minute))
	require.ErrorIs(t, err, errProbe)
	assert.FileExists(t, entry)
	assert.Equal(t, at, r.current())
	// It fails only once the index is gone.
	r.users.list = list
	r.unindexed = func() { r.users.list = func(context.Context) (string, error) { return "", errProbe } }
	_, err = r.look(t.Context(), 0, r.now.Add(time.Minute))
	require.ErrorIs(t, err, errProbe)
	assert.FileExists(t, entry, "it stays")
}

// The disk is full: the state cannot be stored, and the old folders go all the same.
func TestGoCacheFolders_TheStateCannotBeStored(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root may write everywhere")
	}
	r := newCacheRig(t)
	r.write(r.was, 13*gb, 0)
	r.step(0)
	r.write(r.current(), 13*gb, 0)
	at := r.current()
	require.NoError(t, os.Chmod(filepath.Dir(r.file), 0o500))                      //nolint:gosec // a folder needs the x bit
	t.Cleanup(func() { assert.NoError(t, os.Chmod(filepath.Dir(r.file), 0o700)) }) //nolint:gosec // as above
	_, err := r.look(t.Context(), 0, r.now.Add(time.Minute))
	require.ErrorIs(t, err, os.ErrPermission)
	r.wentAway(r.was)
	assert.Equal(t, at, r.current(), "the setting does not move without it")
}

func TestGoCacheFolders_ADamagedState(t *testing.T) {
	t.Parallel()
	for name, damage := range map[string]func(file string) error{
		"empty": func(file string) error { return os.WriteFile(file, nil, 0o600) },
		"gone":  os.Remove,
	} {
		r := newCacheRig(t)
		r.write(r.was, 13*gb, 0)
		r.step(0)
		require.NoError(t, damage(r.file), name)
		r.restart()
		r.step(time.Minute)
		r.step(time.Minute)
		r.wentAway(r.was, name)
		require.NoError(t, damage(r.file), name)
		if r.goCacheFolders = r.runner(r.dir, 0, r.file); name == "gone" {
			r.goCacheFolders = r.runner("", 20*gb, r.file) // the other way to switch it off
		}
		r.step(time.Minute)
		assert.Equal(t, r.was, r.current(), "%s: the old value has a second copy", name)
		assert.True(t, r.step(time.Minute).over, name)
		assert.NoDirExists(t, filepath.Join(filepath.Dir(r.was), cacheBuilds), name)
	}
}

// The owner sets GOCACHE while a new folder is filled.
func TestGoCacheFolders_TheOwnerIsFaster(t *testing.T) {
	t.Parallel()
	r := newCacheRig(t)
	r.write(r.was, 13*gb, 0)
	r.written = func() { r.set("/their/own") }
	_, err := r.look(t.Context(), 0, r.now)
	require.ErrorIs(t, err, errGoCacheSet)
	assert.Equal(t, "/their/own", r.current())
	r.written = nil
	assert.True(t, r.step(time.Minute).foreign)
	r.step(time.Minute)
	r.wentAway(r.numbered(1))
}

// A setting that cannot be written does not make a new folder every minute.
func TestGoCacheFolders_AFailedMoveWaits(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root may write everywhere")
	}
	r := newCacheRig(t)
	r.write(r.was, 13*gb, 0)
	home := filepath.Dir(r.settings)
	require.NoError(t, os.Chmod(home, 0o500)) //nolint:gosec // a folder needs the x bit
	_, err := r.look(t.Context(), 0, r.now)
	require.ErrorIs(t, err, os.ErrPermission)
	require.NoError(t, os.Chmod(home, 0o700)) //nolint:gosec // as above
	assert.Empty(t, r.step(time.Minute).movedTo)
	assert.Equal(t, "2", r.step(moveAgain).movedTo)
}

func TestGoCacheFolders_ALinkForBuilds(t *testing.T) {
	t.Parallel()
	r := newCacheRig(t)
	r.write(r.was, 13*gb, 0)
	require.NoError(t, os.Symlink(t.TempDir(), filepath.Join(r.dir, cacheBuilds)))
	_, err := r.look(t.Context(), 0, r.now)
	require.ErrorContains(t, err, "not a link")
	assert.Equal(t, r.was, r.current())
}

// The cache from before is reached over a link: its files go over, it stays.
func TestGoCacheFolders_ALinkedCache(t *testing.T) {
	t.Parallel()
	r := newCacheRig(t)
	link := filepath.Join(r.dir, "link")
	require.NoError(t, os.Symlink(r.was, link))
	r.set(link)
	entry := r.write(r.was, 9*gb, 0)
	r.write(r.was, 4*gb, time.Hour)
	require.Equal(t, "1", r.step(0).movedTo)
	assert.FileExists(t, in(r.current(), entry))
	r.step(time.Minute)
	assert.FileExists(t, entry)
}

// A folder that cannot be read does not stop the rest.
func TestGoCacheFolders_AnUnreadableFolder(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root may read everything")
	}
	r := newCacheRig(t)
	hidden := filepath.Dir(r.write(r.was, gb, 0))
	entry := r.write(r.was, 9*gb, 0)
	r.write(r.was, 4*gb, time.Hour)
	require.NoError(t, os.Chmod(hidden, 0))
	t.Cleanup(func() { assert.NoError(t, os.Chmod(hidden, 0o700)) }) //nolint:gosec // a folder needs the x bit
	l, err := r.look(t.Context(), 0, r.now)
	require.ErrorIs(t, err, os.ErrPermission)
	assert.Equal(t, "1", l.movedTo)
	assert.FileExists(t, in(r.current(), entry))
}

// Files that always go over fill the folder: it does not move on for nothing.
func TestGoCacheFolders_NothingToLeaveBehind(t *testing.T) {
	t.Parallel()
	r := newCacheRig(t)
	fuzz := r.write(r.was, 13*gb, 0)
	kept := filepath.Join(r.was, "fuzz", "example.org", "FuzzA", "x")
	require.NoError(t, os.MkdirAll(filepath.Dir(kept), 0o750))
	require.NoError(t, os.Rename(fuzz, kept))
	r.write(r.was, gb, 0)
	assert.Empty(t, r.step(0).movedTo)
	program := filepath.Join(r.was, "0a", filepath.Base(goEntry("", "0a", "d")), "templ")
	require.NoError(t, os.MkdirAll(filepath.Dir(program), 0o750))
	goCacheFile(t, program, 1, 0)
	r.write(r.was, gb, 0)
	require.Equal(t, "1", r.step(time.Minute).movedTo)
	assert.FileExists(t, filepath.Join(r.current(), "fuzz", "example.org", "FuzzA", "x"))
	_, err := os.Stat(filepath.Join(r.current(), "0a", filepath.Base(filepath.Dir(program))))
	assert.ErrorIs(t, err, os.ErrNotExist, "Go makes a program again")
}

// An old runner still ends while the new one has begun.
func TestGoCacheFolders_TwoRunners(t *testing.T) {
	t.Parallel()
	r := newCacheRig(t)
	r.write(r.was, 13*gb, 0)
	other := r.runner(r.dir, r.limit, r.file)
	r.written = func() {
		l, err := other.look(t.Context(), 0, r.now)
		assert.NoError(t, err)
		assert.Equal(t, cacheLook{busy: true}, l, "it does nothing")
	}
	assert.Equal(t, "1", r.step(0).movedTo)
	assert.DirExists(t, r.current())
}

func TestGoCacheFolders_RestsAfterAMove(t *testing.T) {
	t.Parallel()
	r := newCacheRig(t)
	r.write(r.was, 13*gb, 0)
	r.step(0)
	r.restart()
	r.step(time.Second)
	assert.DirExists(t, r.was, "a tool may still read what go told it")
	r.step(time.Minute)
	r.wentAway(r.was)
}
