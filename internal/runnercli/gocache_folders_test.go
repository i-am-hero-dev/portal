package runnercli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// What was used last before a move comes first at the next one too.
func TestGoCacheFolders_TheOrderStays(t *testing.T) {
	t.Parallel()
	r := newCacheRig(t)
	made := make([]string, 0, 13)
	for n := range 13 {
		made = append(made, r.write(r.was, gb, time.Duration(n)*time.Minute))
	}
	r.step(0)
	for range 4 {
		r.write(r.current(), gb, 0)
	}
	require.Equal(t, "2", r.step(time.Minute).movedTo)
	assert.FileExists(t, in(r.current(), made[0]))
	assert.FileExists(t, in(r.current(), made[4]))
	assert.NoFileExists(t, in(r.current(), made[5]))
}

// The cache moves on with what was used last; the folder before goes when its builds end.
func TestGoCacheFolders_ABuildKeepsItsFolder(t *testing.T) {
	t.Parallel()
	r := newCacheRig(t)
	old, mid, fresh := r.write(r.was, 4*gb, 5*time.Hour), r.write(r.was, 5*gb, 2*time.Hour), r.write(r.was, 4*gb, 0)
	r.build("20", r.now.Add(-26*time.Hour), "")
	l := r.step(time.Second)
	assert.Equal(t, "1", l.movedTo)
	assert.Equal(t, r.numbered(1), r.current())
	assert.Equal(t, "GOFLAGS=-trimpath\nGOPROXY=direct\nGOCACHE=DIR/builds/1\n", r.setting())
	assert.FileExists(t, in(r.current(), fresh))
	assert.FileExists(t, in(r.current(), mid))
	assert.NoFileExists(t, in(r.current(), old), "the one used longest ago goes first")

	l = r.step(26 * time.Hour)
	assert.FileExists(t, old, "its build runs, however long")
	require.NotNil(t, l.oldest)
	assert.Equal(t, "20", l.oldest.pid)
	r.build("21", r.now, "") // began after the move
	delete(r.ps, "20")
	l = r.step(time.Minute)
	assert.Contains(t, l.removed, "build")
	r.wentAway(r.was)
	assert.DirExists(t, r.current())
}

// Go gives an output that is there already no new time when a build makes it again: the
// action that names it has one.
func TestGoCacheFolders_AnOutputMadeAgain(t *testing.T) {
	t.Parallel()
	r := newCacheRig(t)
	again, old := r.write(r.was, gb, 5*time.Hour), r.write(r.was, gb, 4*time.Hour)
	id := strings.TrimSuffix(filepath.Base(again), "-d")
	action := filepath.Join(r.was, "ff", strings.Repeat("ff", 32)+"-a")
	goCacheFile(t, action, 0, 0)
	require.NoError(t, os.WriteFile(action, []byte("v1 "+strings.Repeat("ff", 32)+" "+id+" 1 1\n"), 0o600))
	for range 9 {
		r.write(r.was, gb, time.Hour)
	}
	r.write(r.was, 2*gb, 5*time.Hour)
	require.Equal(t, "1", r.step(0).movedTo)
	assert.FileExists(t, in(r.current(), again))
	assert.FileExists(t, in(r.current(), action))
	assert.NoFileExists(t, in(r.current(), old))
}

// Two names of one file count once.
func TestGoCacheFolders_LinksCountOnce(t *testing.T) {
	t.Parallel()
	r := newCacheRig(t)
	r.build("20", r.now, "")
	for range 13 {
		r.write(r.was, gb, time.Minute)
	}
	r.step(0)
	l := r.step(time.Minute)
	assert.Equal(t, int64(13), l.total/gb)
	assert.Equal(t, int64(9), l.current/gb, "half the limit, with the README")
	assert.Equal(t, 2, l.folders)
}

// S1: unused for six hours, since the latest moment Go can have used it, and the cache is
// under its limit.
func TestGoCacheFolders_SixHours(t *testing.T) {
	t.Parallel()
	r := newCacheRig(t)
	old, young := r.write(r.was, gb, 7*time.Hour), r.write(r.was, gb, 6*time.Hour)
	next := r.write(r.was, gb, 6*time.Hour+55*time.Minute)
	assert.Empty(t, r.step(0).movedTo)
	assert.Equal(t, "1", r.step(2*time.Minute).movedTo)
	r.step(time.Minute)
	assert.NoFileExists(t, old)
	assert.NoFileExists(t, in(r.current(), old))
	assert.FileExists(t, in(r.current(), young))
	assert.Empty(t, r.step(5*time.Minute).movedTo, "a folder is not left every minute for that")
	assert.Equal(t, "2", r.step(5*time.Minute).movedTo)
	assert.NoFileExists(t, in(r.current(), next))
	assert.Equal(t, "3", r.step(55*time.Minute).movedTo)
	assert.NoFileExists(t, in(r.current(), young))
}

// The disk is short: the cache gives way under its limit.
func TestGoCacheFolders_ShortDisk(t *testing.T) {
	t.Parallel()
	r := newCacheRig(t)
	old, fresh := r.write(r.was, 3*gb, time.Hour), r.write(r.was, 3*gb, 0)
	_, err := r.look(t.Context(), 2*gb, r.now)
	require.NoError(t, err)
	assert.FileExists(t, in(r.numbered(1), fresh))
	assert.NoFileExists(t, in(r.numbered(1), old))
}

// Only the runner's folders and the one before them go, and only when they are caches in
// goCacheDir.
func TestGoCacheFolders_WhatIsNotTouched(t *testing.T) {
	t.Parallel()
	r := newCacheRig(t)
	other := filepath.Join(r.dir, "other")
	r.cache(other)
	notes := goCacheFile(t, filepath.Join(r.numbered(7), "notes.txt"), 1, 0)
	named := goCacheFile(t, filepath.Join(r.dir, cacheBuilds, "mine", "x"), 1, 0)
	gone := goCacheFile(t, filepath.Join(r.dir, cacheBuilds, "mine.gone", "x"), 1, 0)
	beside := goCacheFile(t, filepath.Join(r.was+cacheGone, "x"), 1, 0)
	require.NoError(t, os.Symlink(filepath.Dir(notes), filepath.Join(r.dir, cacheBuilds, "3"+cacheGone)))
	outside := newGoCache(t)
	require.NoError(t, os.Symlink(outside, r.numbered(8)))
	r.write(r.was, 13*gb, 0)
	assert.Equal(t, "9", r.step(0).movedTo, "a number is never used twice")
	r.step(time.Minute)
	r.wentAway(r.was)
	for _, path := range []string{other, notes, named, gone, beside, filepath.Join(r.dir, cacheBuilds, "3"+cacheGone), filepath.Join(outside, "README")} {
		_, err := os.Stat(path)
		assert.NoError(t, err)
	}
}
