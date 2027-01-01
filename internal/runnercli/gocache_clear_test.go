package runnercli

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A shard that is a link to a folder of somebody else: only the link goes.
func TestGoCacheFolders_AShardThatIsALink(t *testing.T) {
	t.Parallel()
	r := newCacheRig(t)
	other := t.TempDir()
	hash := strings.Repeat("00", 32)
	names := []string{"report-a", hash + "-a", hash + "-d"}
	theirs := make([]string, 0, len(names))
	for _, name := range names {
		theirs = append(theirs, goCacheFile(t, filepath.Join(other, name), 1, 0))
	}
	r.made = 1
	r.write(r.was, 13*gb, 0)
	mine := goCacheFile(t, filepath.Join(r.was, "02", "report-a"), 1, 0)
	require.NoError(t, os.Symlink(other, filepath.Join(r.was, "00")))
	require.NoError(t, os.Symlink(other, filepath.Join(r.was, "02", hash+"-d")))
	require.NoError(t, os.Symlink(other, filepath.Join(r.was, "02", hash+"-a")))
	require.NoError(t, os.Mkdir(filepath.Join(r.was, "02", strings.Repeat("02", 32)+"-a"), 0o750))
	require.NoError(t, os.Symlink(other, filepath.Join(r.was, "more")))
	goCacheFile(t, filepath.Join(r.was, "fuzz", "demo", "x"), 1, 0)
	require.NoError(t, os.Symlink(other, filepath.Join(r.was, "fuzz", "demo", "y")))
	r.step(0)
	r.unindexed = func() { assert.FileExists(t, mine, "no index entry") }
	assert.Equal(t, []string{"build"}, r.step(time.Minute).removed)
	for _, path := range theirs {
		assert.FileExists(t, path)
	}
	r.wentAway(r.was)
	info, err := os.Lstat(filepath.Join(r.was, "00"))
	require.NoError(t, err)
	assert.True(t, info.IsDir(), "a cache as Go makes it")
}

func TestOpenCache_NoLink(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	link := filepath.Join(t.TempDir(), "1")
	require.NoError(t, os.Symlink(dir, link))
	_, err := openCache(link)
	require.ErrorContains(t, err, "is a link")
	c, err := openCache(realPath(dir))
	require.NoError(t, err)
	require.NoError(t, c.root.Close())
}

// noted is an old cache with an output in each of three parts, unchanged for a day.
func noted(t *testing.T) (c *oldCache, dir string, outputs []string) {
	t.Helper()
	dir = realPath(t.TempDir())
	require.NoError(t, emptyCache(dir))
	for _, shard := range []string{"01", "80", "ff"} {
		outputs = append(outputs, goCacheFile(t, filepath.Join(dir, shard, strings.Repeat(shard, 32)+"-d"), 1, 0))
	}
	day := time.Now().Add(-24 * time.Hour)
	for n := range 256 {
		require.NoError(t, os.Chtimes(filepath.Join(dir, shardName(n)), day, day))
	}
	c, err := openCache(dir)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, c.root.Close()) })
	require.NoError(t, c.note())
	return c, dir, outputs
}

// A part that was read once is read again only when its time says that it was changed.
func TestOldCache_AWriteIntoAPartThatWasReadBefore(t *testing.T) {
	t.Parallel()
	c, dir, outputs := noted(t)
	step := 0
	done, err := c.clear(cacheTrouble{}, func() {
		if step++; step == 0x20 {
			require.False(t, c.shards[0xff].seen.IsZero(), "not read again so far")
			goCacheFile(t, filepath.Join(dir, "ff", strings.Repeat("fe", 32)+"-a"), 1, 0)
		}
	})
	require.NoError(t, err)
	assert.False(t, done)
	assert.Equal(t, 0x20, step)
	assert.NoFileExists(t, outputs[0])
	assert.FileExists(t, outputs[1])
	assert.FileExists(t, outputs[2])
}

// What somebody puts beside the parts after the note stays, and what cannot be removed keeps
// nothing else.
func TestOldCache_TheRestGoesAllTheSame(t *testing.T) {
	t.Parallel()
	c, dir, outputs := noted(t)
	goCacheFile(t, filepath.Join(dir, "fuzz", "demo", "old"), 1, 0)
	require.NoError(t, c.note())
	added := goCacheFile(t, filepath.Join(dir, "fuzz", "demo", "new"), 1, 0)
	locked := filepath.Join(dir, "01")
	require.NoError(t, os.Chmod(locked, 0o500))                      //nolint:gosec // a folder that cannot be written
	t.Cleanup(func() { assert.NoError(t, os.Chmod(locked, 0o700)) }) //nolint:gosec // the test's own
	done, err := c.clear(cacheTrouble{}, nil)
	if os.Geteuid() != 0 {
		require.ErrorIs(t, err, fs.ErrPermission)
		assert.False(t, done)
		assert.FileExists(t, outputs[0])
	}
	assert.NoFileExists(t, outputs[1])
	assert.NoFileExists(t, outputs[2])
	assert.FileExists(t, added)
	assert.NoFileExists(t, filepath.Join(filepath.Dir(added), "old"))
}

// lock makes a folder refuse changes, until the returned function is called.
func lock(t *testing.T, dir string, mode fs.FileMode) (open func()) {
	t.Helper()
	open = func() { require.NoError(t, os.Chmod(dir, 0o700)) } //nolint:gosec // the test's own
	require.NoError(t, os.Chmod(dir, mode))
	t.Cleanup(open)
	return open
}

// An index entry that cannot be removed keeps itself and the output that Go finds by it,
// and nothing else of the folder.
func TestGoCacheFolders_AnIndexEntryThatStays(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("nothing is locked for root")
	}
	r := newCacheRig(t)
	output := r.write(r.was, 1, 0)
	unrelated, gone := r.found(r.was, 13*gb)
	action := strings.Repeat("aa", 32) + cacheIndex
	index := goCacheFile(t, filepath.Join(r.was, "aa", action), 1, 0)
	require.NoError(t, os.WriteFile(index, []byte("v1 "+strings.TrimSuffix(action, cacheIndex)+" "+strings.TrimSuffix(filepath.Base(output), "-d")+" 1 1\n"), 0o600))
	r.step(0)
	fails := func() cacheLook {
		t.Helper()
		r.now = r.now.Add(time.Minute)
		l, err := r.look(t.Context(), 0, r.now)
		require.ErrorIs(t, err, fs.ErrPermission)
		assert.Empty(t, l.removed, "it is not done")
		assert.FileExists(t, output)
		return l
	}

	// What Go finds in a part that cannot be listed is not known.
	unlisted := lock(t, filepath.Dir(index), 0o300)
	fails()
	unlisted()
	assert.FileExists(t, index)
	assert.FileExists(t, unrelated)

	// Nor what it finds by an entry that nobody can read.
	unread := lock(t, filepath.Dir(index), 0o500)
	require.NoError(t, os.Chmod(index, 0))
	fails()
	assert.FileExists(t, unrelated)
	require.NoError(t, os.Chmod(index, 0o600))
	unread()

	open := lock(t, filepath.Dir(index), 0o500)
	fails()
	assert.FileExists(t, index)
	assert.NoFileExists(t, unrelated, "nobody can find it")
	assert.NoFileExists(t, gone)
	assert.Less(t, fails().total, gb, "the next look has the new size")
	open()
	assert.Equal(t, []string{"build"}, r.step(time.Minute).removed)
	r.wentAway(r.was)
}

// A build that is on no list yet writes a new output and puts it into an entry that could
// not be removed, before the note.
func TestOldCache_AnEntryThatStaysIsWrittenAgain(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("nothing is locked for root")
	}
	c, dir, outputs := noted(t)
	id := strings.Repeat("aa", 32)
	index := goCacheFile(t, filepath.Join(dir, "aa", id+cacheIndex), 1, 0)
	names := func(output string) {
		t.Helper()
		require.NoError(t, os.WriteFile(index, []byte("v1 "+id+" "+strings.TrimSuffix(filepath.Base(output), "-d")+" 1 1\n"), 0o600))
	}
	names(outputs[0])
	lock(t, filepath.Dir(index), 0o500)
	var trouble cacheTrouble
	require.NoError(t, c.dropIndex(&trouble))
	require.ErrorIs(t, trouble.err(), fs.ErrPermission)

	added := goCacheFile(t, filepath.Join(dir, "81", strings.Repeat("81", 32)+"-d"), 1, 0)
	names(added)
	require.NoError(t, c.note())
	done, err := c.clear(trouble, nil)
	require.ErrorIs(t, err, fs.ErrPermission)
	assert.False(t, done)
	assert.FileExists(t, added)
	assert.NoFileExists(t, outputs[0], "no entry names it any more")
}
