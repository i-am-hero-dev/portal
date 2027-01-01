package runnercli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// found is an output that Go can find: with the index entry that names it.
func (r *cacheRig) found(folder string, size int64) (output, index string) {
	output = r.write(folder, size, 0)
	id := strings.TrimSuffix(filepath.Base(output), "-d")
	index = filepath.Join(folder, id[:2], id+cacheIndex)
	require.NoError(r.t, os.WriteFile(index, []byte("v1 "+id+" "+id+" 1 1\n"), 0o600))
	return output, index
}

// A build that was given the path begins after the first list of builds, and has found an
// output when the folder is about to go. It opens that at once, in the middle of the
// removal, and again later.
func TestGoCacheFolders_AnOutputFoundDuringTheRemoval(t *testing.T) {
	t.Parallel()
	r := newCacheRig(t)
	output, index := r.found(r.was, 13*gb)
	r.step(0)
	opened := false
	r.unindexed = func() {
		r.build("20", r.now, "GOCACHE="+r.was)
		assert.NoFileExists(t, index, "nobody finds it any more")
		f, err := os.Open(output) //nolint:gosec // the test's own file
		require.NoError(t, err)
		opened = assert.NoError(t, f.Close())
	}
	r.listed = func() { assert.Fail(t, "a build is there") }
	l := r.step(time.Minute)
	require.True(t, opened)
	assert.Empty(t, l.removed)
	assert.FileExists(t, output, "to the end of the build")
	r.unindexed, r.listed = nil, nil
	r.step(time.Hour)
	assert.FileExists(t, output)
	delete(r.ps, "20")
	r.step(time.Minute)
	r.wentAway(r.was)
}

// canOpen: the output can be opened, as a build does with what it has just written.
func canOpen(t *testing.T, path string) {
	t.Helper()
	f, err := os.Open(path) //nolint:gosec // the test's own file
	require.NoError(t, err)
	require.NoError(t, f.Close())
}

// A build begins after the second list too, and has written an output that it will read.
func TestGoCacheFolders_ABuildWritesBeforeTheRemoval(t *testing.T) {
	t.Parallel()
	r := newCacheRig(t)
	old := r.write(r.was, 13*gb, 0)
	r.step(0)
	var output string
	r.listed = func() {
		r.build("20", r.now, "GOCACHE="+r.was)
		output, _ = r.found(r.was, 1)
	}
	r.cleared = func() { assert.Fail(t, "a build has written") }
	assert.Empty(t, r.step(time.Minute).removed)
	canOpen(t, output)
	assert.FileExists(t, old, "it may have made the same again")
	r.listed, r.cleared = nil, nil
	r.step(time.Minute)
	canOpen(t, output)
	delete(r.ps, "20")
	r.step(time.Minute)
	r.wentAway(r.was)
}

// The build begins when a part of the folder is empty. What it writes can be opened at every
// moment, and what is left stays until it ends.
func TestGoCacheFolders_ABuildWritesDuringTheRemoval(t *testing.T) {
	t.Parallel()
	r := newCacheRig(t)
	r.write(r.was, 13*gb, 0)
	for range 9 {
		r.write(r.was, 1, 0)
	}
	last := r.write(r.was, 1, 0)
	r.step(0)
	var output string
	steps := 0
	r.cleared = func() {
		if steps++; steps == 5 {
			output, _ = r.found(r.was, 1)
			r.build("20", r.now, "GOCACHE="+r.was)
		}
		if output != "" {
			canOpen(t, output)
		}
	}
	assert.Empty(t, r.step(time.Minute).removed)
	assert.Equal(t, 5, steps, "it stops")
	canOpen(t, output)
	assert.FileExists(t, last)
	r.cleared = nil
	r.step(time.Minute)
	canOpen(t, output)
	delete(r.ps, "20")
	assert.Equal(t, []string{"build"}, r.step(time.Minute).removed)
	r.wentAway(r.was)
}

// A build that has opened the cache and written nothing yet goes on in the empty one.
func TestGoCacheFolders_ThePathStaysValid(t *testing.T) {
	t.Parallel()
	r := newCacheRig(t)
	r.write(r.was, 13*gb, 0)
	r.step(0)
	assert.Equal(t, []string{"build"}, r.step(time.Minute).removed)
	r.build("20", r.now, "GOCACHE="+r.was)
	output, _ := r.found(r.was, 1) // makes no folder that is not there
	_, err := goCacheRoot(r.was)
	require.NoError(t, err)
	r.step(2 * emptyStay)
	assert.FileExists(t, output)
}

// The empty cache is there for an hour, and as long as a program can hand on its path. What
// a build puts there is a cache like any other.
func TestGoCacheFolders_TheEmptyFolder(t *testing.T) {
	t.Parallel()
	r := newCacheRig(t)
	r.write(r.was, 13*gb, 0)
	r.step(0)
	r.write(r.current(), 13*gb, 0)
	r.step(time.Minute)
	first := r.numbered(1)
	require.Contains(t, r.step(time.Minute).removed, "1")
	require.DirExists(t, first)
	r.build("20", r.now, "GOCACHE="+first)
	output, _ := r.found(first, gb)
	r.step(2 * emptyStay)
	assert.FileExists(t, output)
	delete(r.ps, "20")
	assert.Contains(t, r.step(time.Minute).removed, "1", "it has something to remove again")
	// A server that go run has started, for days.
	r.ps["21"] = strings.Replace(r.line("21", "GOCACHE="+first), "/opt/go/bin/go test", "/tmp/go-build123/b001/exe/hub serve", 1)
	r.step(2 * emptyStay)
	assert.DirExists(t, first)
	delete(r.ps, "21")
	goCacheFile(t, filepath.Join(first, cacheTrim), 1, 0) // every go command leaves that
	assert.Empty(t, r.step(time.Minute).removed, "it is still an empty one")
	assert.NoDirExists(t, first)
	assert.DirExists(t, r.current())
}

func TestDropEmpty_KeepsWhatIsThere(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "1")
	require.NoError(t, emptyCache(dir))
	file := goCacheFile(t, filepath.Join(dir, "7f", "x-d"), 1, 0)
	gone, err := dropEmpty(dir, dir+cacheGone)
	require.NoError(t, err)
	assert.False(t, gone)
	assert.FileExists(t, file)
	assert.FileExists(t, filepath.Join(dir, cacheReadme))
	require.NoError(t, os.Remove(file))
	goCacheFile(t, filepath.Join(dir, cacheTrim), 1, 0)
	gone, err = dropEmpty(dir, dir+cacheGone)
	require.NoError(t, err)
	assert.True(t, gone)
	assert.NoDirExists(t, dir)
	assert.NoDirExists(t, dir+cacheGone)
}

// The runner stops in the middle: the next one ends it, and a build that began meanwhile
// keeps what it has found.
func TestGoCacheFolders_RemovalStoppedHalfway(t *testing.T) {
	t.Parallel()
	stop := errors.New("stopped")
	for name, at := range map[string]func(r *cacheRig, f func()){
		"index gone": func(r *cacheRig, f func()) { r.unindexed = f },
		"listed":     func(r *cacheRig, f func()) { r.listed = f },
		"in between": func(r *cacheRig, f func()) {
			n := 0
			r.cleared = func() {
				if n++; n == 100 {
					f()
				}
			}
		},
	} {
		r := newCacheRig(t)
		early := r.write(r.was, 1, 0)
		r.made = 200
		output, _ := r.found(r.was, 13*gb)
		r.step(0)
		at(r, func() { panic(stop) })
		require.PanicsWithValue(t, stop, func() { r.step(time.Minute) }, name)
		if name == "in between" {
			assert.NoFileExists(t, early)
		}
		r.restart()
		r.build("20", r.now, "GOCACHE="+r.was)
		r.step(time.Minute)
		assert.FileExists(t, output, name)
		delete(r.ps, "20")
		r.step(time.Minute)
		r.wentAway(r.was, name)
		assert.NoDirExists(t, filepath.Join(r.dir, cacheBuilds, "0"+cacheGone), name)
	}
}

// A build ends between two looks: what it held was on the disk until this one.
func TestGoCacheFolders_ThePeakIsBeforeTheRemoval(t *testing.T) {
	t.Parallel()
	r := newCacheRig(t)
	r.build("20", r.now, "")
	r.write(r.was, 13*gb, 0)
	r.step(0)
	r.write(r.was, 2*gb, 0)
	r.write(r.current(), 10*gb, 0)
	delete(r.ps, "20")
	l := r.step(time.Minute)
	assert.Equal(t, []string{"build"}, l.removed)
	assert.EqualValues(t, 25, l.peak/gb)
	assert.EqualValues(t, 10, l.total/gb)
}
