package runnercli

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

func TestHostGoCache_ShortDisk(t *testing.T) {
	t.Parallel()
	r := newCacheRig(t)
	free := 20.0
	core, logs := observer.New(zap.InfoLevel)
	h := &hostGoCache{goCacheFolders: r.goCacheFolders, minFreeGB: 20, freeGB: func(string) (float64, error) { return free, nil }, log: zap.New(core), told: map[string]time.Time{}}
	keep := func(after time.Duration) {
		r.now = r.now.Add(after)
		over, err := h.keep(t.Context(), r.now)
		require.NoError(t, err)
		require.False(t, over)
	}
	fresh, old := r.write(r.was, 2*gb, 0), r.write(r.was, 4*gb, time.Hour)
	keep(0)
	assert.Equal(t, r.was, r.current(), "the disk has just enough")
	free = 19
	keep(time.Minute)
	require.Equal(t, r.numbered(1), r.current())
	assert.FileExists(t, in(r.current(), fresh), "an eighth of the limit stays: something else fills the disk")
	assert.NoFileExists(t, in(r.current(), old))
	r.write(r.current(), 3*gb, 0)
	keep(5 * time.Minute)
	assert.Equal(t, r.numbered(1), r.current(), "not every minute")
	keep(5 * time.Minute)
	assert.Equal(t, r.numbered(2), r.current())
	assert.NotZero(t, logs.FilterField(zap.Bool("diskShort", true)).Len())
}

func TestHostGoCache_WhatItSays(t *testing.T) {
	t.Parallel()
	r := newCacheRig(t)
	core, logs := observer.New(zap.InfoLevel)
	h := &hostGoCache{goCacheFolders: r.goCacheFolders, freeGB: func(string) (float64, error) { return 500, nil }, log: zap.New(core), told: map[string]time.Time{}}
	keep := func(after time.Duration) *observer.LoggedEntry {
		r.now = r.now.Add(after)
		_, err := h.keep(t.Context(), r.now)
		require.NoError(t, err)
		if all := logs.TakeAll(); len(all) == 1 {
			return &all[0]
		}
		return nil
	}
	r.build("20", r.now, "TOKEN=abc")
	r.write(r.was, 13*gb, 0)
	require.NotNil(t, keep(0))
	assert.Nil(t, keep(time.Minute), "nothing new")
	r.write(r.was, 9*gb, 0)
	keep(time.Minute)
	e := keep(hostCacheTell)
	require.NotNil(t, e)
	assert.Equal(t, zap.WarnLevel, e.Level)
	said := e.ContextMap()
	assert.EqualValues(t, 22, said["peakMB"].(int64)>>10)
	assert.Equal(t, "go 20", said["oldestBuild"], "never what it was given")
	r.set("/their/own")
	keep(0)
	e = keep(hostCacheTell)
	require.NotNil(t, e)
	assert.Contains(t, e.Message, "set by hand")

	h.tellError(t.Context(), "x", errProbe, r.now)
	h.tellError(t.Context(), "x", errProbe, r.now.Add(time.Minute))
	assert.Equal(t, 1, logs.Len(), "the same error is told once in a while")
}

// Idle data goes back under the budget: what nobody used for 6 hours, and all folders together.
func TestHostGoCache_IdleGoesBackUnderTheBudget(t *testing.T) {
	t.Parallel()
	r := newCacheRig(t)
	h := &hostGoCache{goCacheFolders: r.goCacheFolders, freeGB: func(string) (float64, error) { return 500, nil }, log: zap.NewNop(), told: map[string]time.Time{}}
	fresh, unused := r.write(r.was, 8*gb, 0), r.write(r.was, 17*gb, 7*time.Hour+time.Minute)
	for range 3 {
		_, err := h.keep(t.Context(), r.now)
		require.NoError(t, err)
		r.now = r.now.Add(time.Minute)
	}
	assert.NoFileExists(t, unused)
	assert.NoFileExists(t, in(r.current(), unused))
	assert.FileExists(t, in(r.current(), fresh))
	l := r.step(0)
	assert.Less(t, l.total, 8*gb+1<<20)
}

// A running build keeps its folder past the budget; when it has ended, that goes.
func TestHostGoCache_ABuildPastTheBudget(t *testing.T) {
	t.Parallel()
	r := newCacheRig(t)
	core, logs := observer.New(zap.WarnLevel)
	h := &hostGoCache{goCacheFolders: r.goCacheFolders, freeGB: func(string) (float64, error) { return 500, nil }, log: zap.New(core), told: map[string]time.Time{}}
	keep := func(after time.Duration) {
		r.now = r.now.Add(after)
		_, err := h.keep(t.Context(), r.now)
		require.NoError(t, err)
	}
	r.build("20", r.now, "")
	own := []string{r.write(r.was, 13*gb, 0), r.write(r.was, 9*gb, time.Hour)}
	keep(0)
	first := logs.TakeAll()
	require.Len(t, first, 1, "at once: the build may end before the next look")
	assert.Equal(t, "go 20", first[0].ContextMap()["oldestBuild"])
	assert.EqualValues(t, 22, first[0].ContextMap()["peakMB"].(int64)>>10)
	r.write(r.current(), 4*gb, 0)
	keep(hostCacheTell)
	for _, entry := range own {
		assert.FileExists(t, entry, "whole until the build ends")
	}
	said := logs.FilterField(zap.String("oldestBuild", "go 20")).All()
	require.NotEmpty(t, said)
	assert.EqualValues(t, 26, said[len(said)-1].ContextMap()["peakMB"].(int64)>>10)
	delete(r.ps, "20")
	keep(time.Minute)
	r.wentAway(r.was)
	assert.LessOrEqual(t, r.step(time.Minute).total, r.limit)
}

// The only build ends while the new folder is filled: the first warning names it all the same.
func TestHostGoCache_TheBuildEndsDuringTheMove(t *testing.T) {
	t.Parallel()
	r := newCacheRig(t)
	core, logs := observer.New(zap.WarnLevel)
	h := &hostGoCache{goCacheFolders: r.goCacheFolders, freeGB: func(string) (float64, error) { return 500, nil }, log: zap.New(core), told: map[string]time.Time{}}
	r.build("20", r.now, "")
	r.write(r.was, 13*gb, 0)
	r.write(r.was, 9*gb, time.Hour)
	r.written = func() {
		delete(r.ps, "20")
		r.build("21", r.now.Add(time.Second), "")
	}
	_, err := h.keep(t.Context(), r.now)
	require.NoError(t, err)
	said := logs.TakeAll()
	require.Len(t, said, 1)
	assert.Equal(t, "go 20", said[0].ContextMap()["oldestBuild"], "not the younger one")
}

// A build goes past the budget in the folder that the cache has left, right after a line.
func TestHostGoCache_SaysAtOnceThatItIsOver(t *testing.T) {
	t.Parallel()
	r := newCacheRig(t)
	core, logs := observer.New(zap.InfoLevel)
	h := &hostGoCache{goCacheFolders: r.goCacheFolders, freeGB: func(string) (float64, error) { return 500, nil }, log: zap.New(core), told: map[string]time.Time{}}
	keep := func() []observer.LoggedEntry {
		_, err := h.keep(t.Context(), r.now)
		require.NoError(t, err)
		r.now = r.now.Add(time.Minute)
		return logs.TakeAll()
	}
	r.build("20", r.now, "")
	r.write(r.was, 13*gb, 0)
	require.Len(t, keep(), 1)
	r.write(r.was, 9*gb, 0)
	said := keep()
	require.Len(t, said, 1)
	assert.Equal(t, zap.WarnLevel, said[0].Level)
	assert.Equal(t, "go 20", said[0].ContextMap()["oldestBuild"])
	assert.Empty(t, keep(), "not every minute")
	delete(r.ps, "20")
	said = keep()
	require.Len(t, said, 1, "the folder went")
	assert.EqualValues(t, 22, said[0].ContextMap()["peakMB"].(int64)>>10)
	assert.Less(t, said[0].ContextMap()["totalMB"].(int64)>>10, int64(14))
}

// Go refuses to work at all with a GOCACHE that is no absolute path.
func TestNewHostGoCache_OnlyAnAbsoluteFolder(t *testing.T) {
	t.Parallel()
	for dir, want := range map[string]string{"~/gocache": "", "gocache": "", "": "", "/a b": "/a b", "/a": "/a"} {
		assert.Equal(t, want, newHostGoCache(&Config{GoCacheDir: dir}, zap.NewNop()).dir, dir)
	}
	s := &goSetting{file: filepath.Join(t.TempDir(), "env")}
	for _, v := range []string{"~/x", "x", "/a\nGOFLAGS=-x"} {
		require.Error(t, s.put("", v), v)
	}
	assert.NoFileExists(t, s.file)
}
