package runnercli

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/pkg/utc"
)

// turnRig has an old folder with two entries that may go at the next look, and a slot.
func turnRig(t *testing.T, wait time.Duration) (r *cacheRig, first, second string) {
	t.Helper()
	r = newCacheRig(t)
	first, second = r.write(r.was, 7*gb, 0), r.write(r.was, 6*gb, 0)
	r.step(0)
	require.Equal(t, r.numbered(1), r.current())
	r.slot, r.wait = make(chan struct{}, 1), wait
	return r, first, second
}

type looked struct {
	l   cacheLook
	err error
}

// lookBeside looks while the test goes on.
func (r *cacheRig) lookBeside(ctx context.Context) <-chan looked {
	r.now = r.now.Add(time.Minute)
	out := make(chan looked, 1)
	go func() {
		l, err := r.look(ctx, 0, r.now)
		out <- looked{l, err}
	}()
	return out
}

func TestGoCacheFolders_WaitsForACopy(t *testing.T) {
	t.Parallel()
	r, first, second := turnRig(t, time.Hour)
	r.slot <- struct{}{}
	out := r.lookBeside(t.Context())
	assert.Never(t, func() bool { return len(out) > 0 }, 200*time.Millisecond, 20*time.Millisecond)
	assert.FileExists(t, first)
	assert.FileExists(t, second)
	<-r.slot
	got := <-out
	require.NoError(t, got.err)
	assert.Equal(t, []string{"build"}, got.l.removed)
	r.wentAway(r.was)
	assert.Empty(t, r.slot, "the slot is free again")
}

func TestGoCacheFolders_ACopyBetweenTwoParts(t *testing.T) {
	t.Parallel()
	r, first, second := turnRig(t, time.Hour)
	copying := make(chan struct{})
	parts := 0
	r.cleared = func() {
		if parts++; parts == 1 {
			r.slot <- struct{}{} // it is free between two parts
			close(copying)
		}
	}
	out := r.lookBeside(t.Context())
	<-copying
	assert.Never(t, func() bool { return len(out) > 0 }, 200*time.Millisecond, 20*time.Millisecond)
	assert.NoFileExists(t, first)
	assert.FileExists(t, second)
	<-r.slot
	require.NoError(t, (<-out).err)
	r.wentAway(r.was)
}

func TestGoCacheFolders_CopiesWithoutEnd(t *testing.T) {
	t.Parallel()
	r, _, _ := turnRig(t, 200*time.Millisecond)
	r.slot <- struct{}{}
	took := utc.Stopwatch()
	assert.Equal(t, []string{"build"}, r.step(time.Minute).removed)
	assert.Less(t, took(), 30*time.Second, "one limit for all 512 waits, each with its own would be 100 s")
	assert.Len(t, r.slot, 1, "the copy still has its slot")
}

func TestGoCacheFolders_StoppedWhileItWaits(t *testing.T) {
	t.Parallel()
	r, first, _ := turnRig(t, time.Hour)
	r.slot <- struct{}{}
	ctx, stop := context.WithCancel(t.Context())
	out := r.lookBeside(ctx)
	assert.Never(t, func() bool { return len(out) > 0 }, 200*time.Millisecond, 20*time.Millisecond)
	stop()
	require.ErrorIs(t, (<-out).err, context.Canceled)
	assert.FileExists(t, first)
	r.restart()
	r.step(time.Minute)
	r.wentAway(r.was)
}

func TestGoCacheFolders_ABuildWritesDuringTheWait(t *testing.T) {
	t.Parallel()
	r, _, second := turnRig(t, time.Hour)
	copying := make(chan struct{})
	parts := 0
	r.cleared = func() {
		if parts++; parts == 1 {
			r.slot <- struct{}{}
			close(copying)
		}
	}
	out := r.lookBeside(t.Context())
	<-copying
	fresh := r.write(r.was, 1, 0)
	<-r.slot
	require.NoError(t, (<-out).err)
	assert.FileExists(t, fresh)
	assert.FileExists(t, second, "the rest stays until that build ends")
	assert.Empty(t, r.slot)
}

func TestHostGoCache_ShortDiskWaitsForNoCopy(t *testing.T) {
	t.Parallel()
	r, _, _ := turnRig(t, time.Hour)
	r.slot <- struct{}{}
	h := &hostGoCache{goCacheFolders: r.goCacheFolders, minFreeGB: 20, freeGB: func(string) (float64, error) { return 19, nil }, log: zap.NewNop(), told: map[string]time.Time{}}
	_, err := h.keep(t.Context(), r.now.Add(time.Minute))
	require.NoError(t, err)
	r.wentAway(r.was)
}

// Many short copies use up the same limit.
func TestCopyTurns_ShortWaitsAddUp(t *testing.T) {
	t.Parallel()
	c := copyTurns{slot: make(chan struct{}, 1), wait: 300 * time.Millisecond}
	c.begin(t.Context())
	beside := 0
	for range 5 {
		c.slot <- struct{}{}
		free := time.AfterFunc(100*time.Millisecond, func() { <-c.slot })
		done, err := c.turn.take()
		require.NoError(t, err)
		if free.Stop() { // the copy still runs
			beside++
			<-c.slot
		}
		done()
	}
	assert.NotZero(t, beside)
	assert.True(t, c.waited)
}

// The runner's own upkeep shares the slot of the copies.
func TestNewHostGoCache_TakesTurnsWithTheCopies(t *testing.T) {
	t.Parallel()
	h := newHostGoCache(&Config{DataDir: t.TempDir()}, zap.NewNop())
	assert.Equal(t, copySlot, h.slot)
	assert.Equal(t, turnWait, h.wait)
}
