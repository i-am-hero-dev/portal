package runnercli

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Both copies of the state are gone: Go's default is all that can come back.
func TestGoCacheFolders_TheOldValueIsLost(t *testing.T) {
	t.Parallel()
	r := newCacheRig(t)
	r.write(r.was, 13*gb, 0)
	assert.False(t, r.step(0).forgotten)
	require.NoError(t, os.Remove(r.file))
	require.NoError(t, os.Remove(filepath.Join(r.dir, cacheBuilds, wasFile)))
	r.goCacheFolders = r.runner(r.dir, 0, r.file)
	assert.True(t, r.step(time.Minute).forgotten, "the log says so")
	assert.Empty(t, r.value())
}

// Switched off from the start: there is no folder and nothing to put back.
func TestGoCacheFolders_NeverOn(t *testing.T) {
	t.Parallel()
	r := newCacheRig(t)
	r.goCacheFolders = r.runner(r.dir, 0, r.file)
	assert.True(t, r.step(0).over)
	assert.Equal(t, r.was, r.current())
	assert.NoDirExists(t, filepath.Join(r.dir, cacheBuilds))
}

// The state is lost and goCacheDir is another one: the runner's folder is not the owner's.
func TestGoCacheFolders_LostAndAnotherFolder(t *testing.T) {
	t.Parallel()
	r := newCacheRig(t)
	r.write(r.was, 13*gb, 0)
	r.step(0)
	from := r.current()
	require.NoError(t, os.Remove(r.file))
	r.goCacheFolders = r.runner(realPath(t.TempDir()), 20*gb, r.file)
	r.step(time.Minute)
	assert.Equal(t, r.was, r.current())
	r.step(time.Minute)
	r.wentAway(from)
}

// The disk gets full right after the move: the time of the move is known all the same.
func TestGoCacheFolders_TheLastStoreFails(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root may write everywhere")
	}
	r := newCacheRig(t)
	r.write(r.was, 13*gb, 0)
	state := filepath.Dir(r.file)
	r.written = func() { assert.NoError(t, os.Chmod(state, 0o500)) } //nolint:gosec // a folder needs the x bit
	t.Cleanup(func() { assert.NoError(t, os.Chmod(state, 0o700)) })  //nolint:gosec // as above
	for range 2 {
		_, err := r.tryStep(time.Minute)
		require.ErrorIs(t, err, os.ErrPermission)
	}
	assert.Equal(t, r.numbered(1), r.current())
	r.wentAway(r.was)
}

// A README that cannot be read right now is no reason to forget the folder: later it would
// count as one that nobody has used.
func TestGoCacheFolders_NotReadableForAMoment(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root may read everything")
	}
	r := newCacheRig(t)
	r.write(r.was, 13*gb, 0)
	r.step(0)
	at := r.current()
	entry := r.write(at, 13*gb, 0)
	r.build("20", r.now, "")
	r.step(time.Minute)
	require.NotEqual(t, at, r.current())
	require.NoError(t, os.Chmod(filepath.Join(at, "README"), 0))
	_, err := r.look(t.Context(), 0, r.now.Add(time.Minute))
	require.ErrorIs(t, err, os.ErrPermission)
	require.NoError(t, os.Chmod(filepath.Join(at, "README"), 0o600))
	r.step(2 * time.Minute)
	assert.FileExists(t, entry)
}
