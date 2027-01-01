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

func TestGoCacheFolders_AfterARestart(t *testing.T) {
	t.Parallel()
	r := newCacheRig(t)
	r.build("20", r.now, "")
	r.step(time.Second)
	first := r.write(r.was, 13*gb, 0)
	r.step(time.Minute)
	r.write(r.current(), 13*gb, 0)
	at1 := r.current()
	r.step(time.Minute)
	require.Equal(t, r.numbered(2), r.current())
	r.step(time.Minute)
	assert.FileExists(t, first)
	r.wentAway(at1, "the build was seen before that folder")

	r = newCacheRig(t)
	r.build("20", r.now, "")
	r.step(time.Second)
	first = r.write(r.was, 13*gb, 0)
	r.step(time.Minute)
	second := r.write(r.current(), 13*gb, 0)
	r.restart()
	r.step(time.Minute)
	r.step(time.Minute)
	assert.FileExists(t, first)
	assert.FileExists(t, second, "not known any more which one it uses")
	delete(r.ps, "20")
	r.step(time.Minute)
	assert.NoFileExists(t, first)
	assert.NoFileExists(t, second)

	// Without the state nothing is known about the folders: running builds keep them all.
	r.build("21", r.now, "")
	last := r.write(r.current(), 13*gb, 0)
	r.step(time.Minute)
	require.NoError(t, os.Remove(r.file))
	r.restart()
	r.step(time.Minute)
	assert.FileExists(t, last)
	delete(r.ps, "21")
	r.step(time.Minute)
	assert.NoFileExists(t, last)
}

func TestGoCacheFolders_StoppedHalfway(t *testing.T) {
	t.Parallel()
	r := newCacheRig(t)
	r.write(r.was, 9*gb, 2*time.Hour)
	entry := r.write(r.was, 4*gb, 0)
	stop := errors.New("stopped")
	// Before the setting moves: the folder is made, the state is stored.
	r.written = func() { panic(stop) }
	require.PanicsWithValue(t, stop, func() { _, _ = r.look(t.Context(), 0, r.now) })
	assert.Equal(t, r.was, r.current())
	r.restart()
	assert.Equal(t, "2", r.step(time.Minute).movedTo)
	assert.FileExists(t, in(r.numbered(2), entry))
	// After it moved, before the state says so.
	st, err := loadCacheState(r.file)
	require.NoError(t, err)
	st.folder(r.was).Until = time.Time{}
	require.NoError(t, st.save(r.file))
	r.build("20", r.now, "")
	r.restart()
	r.step(10 * time.Second)
	assert.FileExists(t, entry, "it may have begun before the move")
	delete(r.ps, "20")
	r.step(time.Minute)
	r.wentAway(r.was)
	r.wentAway(r.numbered(1), "nobody has used it")
	// While a folder is filled or removed.
	making, gone := goCacheFile(t, filepath.Join(r.numbered(9)+cacheMaking, "x"), 1, 0), goCacheFile(t, filepath.Join(r.dir, cacheBuilds, "0"+cacheGone, "x"), 1, 0)
	r.step(time.Minute)
	assert.NoFileExists(t, making)
	assert.NoFileExists(t, gone)
	st, err = loadCacheState(r.file)
	require.NoError(t, err)
	assert.Equal(t, r.was, st.Was, "the old value is still known")
}

func TestGoCacheFolders_TheOwnersOwnValue(t *testing.T) {
	t.Parallel()
	r := newCacheRig(t)
	r.write(r.was, 13*gb, 0)
	r.step(0)
	mine := filepath.Join(r.dir, "mine")
	entry := r.write(mine, 30*gb, 9*time.Hour)
	r.cache(mine)
	r.set(mine)
	l := r.step(time.Minute)
	assert.True(t, l.foreign)
	assert.Equal(t, mine, r.current())
	assert.FileExists(t, entry)
	r.step(time.Minute)
	r.wentAway(r.numbered(1), "nobody uses the runner's any more")
	r.set(r.was)
	r.write(r.was, 13*gb, 0)
	r.cache(r.was)
	l = r.step(time.Minute)
	assert.Equal(t, "2", l.movedTo, "with the value from before it goes on")
	r.step(time.Minute)
	assert.FileExists(t, entry, "the owner's folder is not the runner's to remove")
}

func TestGoCacheFolders_SwitchedOff(t *testing.T) {
	t.Parallel()
	for name, off := range map[string]func(r *cacheRig) *goCacheFolders{
		"no limit":  func(r *cacheRig) *goCacheFolders { return r.runner(r.dir, 0, r.file) },
		"no folder": func(r *cacheRig) *goCacheFolders { return r.runner("", 20*gb, r.file) },
	} {
		r := newCacheRig(t)
		r.write(r.was, 13*gb, 0)
		r.step(0)
		r.build("20", r.now, "")
		r.goCacheFolders = off(r)
		l := r.step(time.Minute)
		assert.Equal(t, r.was, r.current(), name)
		assert.Equal(t, "GOFLAGS=-trimpath\nGOPROXY=direct\nGOCACHE="+r.was+"\n", mustRead(t, r.settings), name)
		assert.False(t, l.over, "%s: a build still uses the folder", name)
		assert.DirExists(t, filepath.Dir(filepath.Dir(r.was))+"/", name)
		delete(r.ps, "20")
		assert.True(t, r.step(time.Minute).over, name)
		assert.NoFileExists(t, r.file, name)
		assert.True(t, r.step(time.Minute).over, "%s: nothing to do", name)
	}
	// There was no value: the line goes.
	r := newCacheRig(t)
	r.set("")
	_, err := r.look(t.Context(), 0, r.now)
	require.NoError(t, err)
	st, err := loadCacheState(r.file)
	require.NoError(t, err)
	st.Last = 1
	require.NoError(t, st.save(r.file))
	r.set(r.numbered(1))
	r.limit = 0
	assert.True(t, r.step(time.Minute).over)
	assert.Equal(t, "GOFLAGS=-trimpath\nGOPROXY=direct\n", r.setting())
}

// Another goCacheDir: the old value first, then on from there.
func TestGoCacheFolders_AnotherFolder(t *testing.T) {
	t.Parallel()
	r := newCacheRig(t)
	r.write(r.was, 13*gb, 0)
	r.step(0)
	from := r.numbered(1)
	r.goCacheFolders = r.runner(realPath(t.TempDir()), 20*gb, r.file)
	r.step(time.Minute)
	assert.Equal(t, r.was, r.current())
	assert.True(t, r.step(time.Minute).over)
	r.wentAway(from)
	r.write(r.was, 13*gb, 0)
	r.cache(r.was)
	r.step(time.Minute)
	assert.Equal(t, r.numbered(1), r.current())
	r.step(time.Minute)
	assert.DirExists(t, r.was, "outside of the folder that was allowed")
}

func TestGoSetting_ChangedMeanwhile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	real := filepath.Join(dir, "dotfiles-env")
	require.NoError(t, os.WriteFile(real, []byte("GOPROXY=direct\nGOCACHE=/a\nGOFLAGS=-v"), 0o600))
	s := &goSetting{file: filepath.Join(dir, "env")}
	require.NoError(t, os.Symlink(real, s.file))
	once := true
	s.written = func() {
		if once {
			once = false
			require.NoError(t, os.WriteFile(real, []byte("GOPROXY=off\nGOCACHE=/a\nGOFLAGS=-v"), 0o600))
		}
	}
	require.NoError(t, s.put("/a", "/b"))
	assert.Equal(t, "GOPROXY=off\nGOFLAGS=-v\nGOCACHE=/b\n", mustRead(t, real))
	mode, err := os.Stat(real)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), mode.Mode().Perm())
	info, err := os.Lstat(s.file)
	require.NoError(t, err)
	assert.NotZero(t, info.Mode()&os.ModeSymlink, "the link stays")
	n := 0
	require.NoError(t, os.WriteFile(real, nil, 0o600))
	s.written = func() { n++; require.NoError(t, os.WriteFile(real, []byte{byte('0' + n)}, 0o600)) }
	require.ErrorIs(t, s.put("", "/c"), errGoEnvChanged)
	assert.Equal(t, "3", mustRead(t, real), "somebody else's text stays")
	left, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Len(t, left, 2)

	s = &goSetting{file: filepath.Join(dir, "new", "env")}
	require.NoError(t, s.put("", "/a b"))
	v, err := s.get()
	require.NoError(t, err)
	assert.Equal(t, "/a b", v)
	require.NoError(t, s.put("/a b", ""))
	assert.Empty(t, mustRead(t, s.file))
}

func TestReadGoEnv_WithoutTheVariable(t *testing.T) {
	t.Setenv("GOCACHE", "/given/to/the/runner")
	e, err := readGoEnv(context.Background())
	require.NoError(t, err)
	assert.NotEqual(t, "/given/to/the/runner", e.cache)
	assert.True(t, filepath.IsAbs(e.file))
}

func mustRead(t *testing.T, path string) string {
	t.Helper()
	text, err := os.ReadFile(path)
	require.NoError(t, err)
	return string(text)
}
