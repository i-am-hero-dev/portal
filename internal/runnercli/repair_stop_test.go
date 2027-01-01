package runnercli

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// stoppedStates are the reports of a run that was stopped before its start.
var stoppedStates = []string{model.RunExited, model.RunCleaned}

func TestRepair_AShutdownInTheLastCheck(t *testing.T) {
	t.Parallel()
	for name, lost := range map[string]error{"answered": nil, "answer lost": context.Canceled} {
		ctx, cancel := context.WithCancel(context.Background())
		hub := &repairFake{answers: []func() (string, error){answer("ok")}}
		hub.onReport = func(n int) error {
			if n != 2 { // the first beat, then the last check
				return nil
			}
			cancel()
			return lost
		}
		rec := &launches{}
		l := repairLoop(hub.mock(t), rec)
		l.Beat = time.Hour
		require.NoError(t, l.repair(ctx, repairRun()), name)
		assert.Empty(t, rec.runs, name)
		assert.Equal(t, stoppedStates, hub.states[2:], name)
	}
}

func TestRepair_TheLastCheckIsAskedAgain(t *testing.T) {
	t.Parallel()
	reset := errors.New("connection reset")
	for name, c := range map[string]struct {
		third    error // the answer from the third last check on
		cancel   bool
		launched int
		states   []string // after the first beat and the two lost answers
	}{
		"clear":     {launched: 1, states: []string{model.RunPreparing}},
		"cancel":    {cancel: true, states: append([]string{model.RunPreparing}, stoppedStates...)},
		"stale":     {third: ErrRunGone, states: []string{model.RunPreparing}},
		"no answer": {third: reset},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			asked := false
			hub := &repairFake{answers: []func() (string, error){answer("ok")}, onAsk: func() {}}
			hub.onAsk = func() { hub.mu.Lock(); asked = true; hub.mu.Unlock() }
			checks := 0
			hub.onReport = func(int) error {
				if !asked {
					return nil
				}
				if checks++; checks < 3 {
					return reset
				}
				hub.cancel = c.cancel
				return c.third
			}
			rec := &launches{}
			l := repairLoop(hub.mock(t), rec)
			l.Repair.CheckFor = 200 * time.Millisecond
			err := l.repair(context.Background(), repairRun())
			assert.Len(t, rec.runs, c.launched)
			if c.third != nil {
				require.Error(t, err)
				assert.NotContains(t, hub.states, model.RunExited)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, c.states, hub.states[len(hub.states)-len(c.states):])
		})
	}
}

// A beat sees the cancel while the start is asked, or while the copy is prepared.
func TestRepair_ACancelSeenByABeatEndsTheRun(t *testing.T) {
	t.Parallel()
	for _, during := range []string{"ask", "prepare"} {
		var once sync.Once
		seen := make(chan struct{})
		hub := &repairFake{}
		hub.onReport = func(n int) error {
			if n > 1 {
				hub.cancel = true
				once.Do(func() { close(seen) })
			}
			return nil
		}
		hub.answers = []func() (string, error){func() (string, error) { <-seen; return "", errors.New("reset") }}
		rec := &launches{}
		l := repairLoop(hub.mock(t), rec)
		if during == "prepare" {
			l.Repair.Prepare = func(ctx context.Context, _ *proto.Run) error { <-ctx.Done(); return ctx.Err() }
		}
		require.NoError(t, l.repair(context.Background(), repairRun()), during)
		assert.Empty(t, rec.runs, during)
		assert.Empty(t, hub.ends, during)
		assert.Equal(t, stoppedStates, hub.states[len(hub.states)-2:], during)
		assert.NotContains(t, hub.states[:len(hub.states)-2], model.RunExited, during)
	}
}

func TestRepair_AStaleStartProbesForACancel(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		refused error
		states  []string
	}{
		"cancel":   {states: append([]string{model.RunPreparing, model.RunPreparing}, stoppedStates...)},
		"requeued": {refused: ErrRunGone, states: []string{model.RunPreparing, model.RunPreparing}},
	} {
		hub := &repairFake{answers: []func() (string, error){answer("stale_lease")}}
		hub.onReport = func(n int) error {
			if n == 1 {
				return nil
			}
			hub.cancel = true
			return c.refused
		}
		rec := &launches{}
		l := repairLoop(hub.mock(t), rec)
		l.Beat = time.Hour
		require.NoError(t, l.repair(context.Background(), repairRun()), name)
		assert.Empty(t, rec.runs, name)
		assert.Equal(t, c.states, hub.states, name)
	}
}

// The cancel lands after the last answered report, so the end of the run is refused.
func TestRepair_ACancelDuringTheEndStopsTheRun(t *testing.T) {
	t.Parallel()
	for _, ending := range []string{"prepare", "launch"} {
		hub := &repairFake{answers: []func() (string, error){answer("ok")}, ended: "stale_lease"}
		cancel := func() { hub.mu.Lock(); hub.cancel = true; hub.mu.Unlock() }
		l := &Loop{Hub: hub.mock(t), Cfg: &Config{DataDir: "/nonexistent"}, Log: zap.NewNop(), Beat: time.Hour}
		if ending == "prepare" {
			l.Repair.Prepare = func(context.Context, *proto.Run) error { cancel(); return errors.New("clone failed") }
		} else {
			l.Repair.Launch = func(ctx context.Context, r *proto.Run) error { cancel(); return l.repairNotBuilt(ctx, r) }
		}
		require.NoError(t, l.repair(context.Background(), repairRun()), ending)
		assert.Len(t, hub.ends, 1, ending)
		assert.Equal(t, stoppedStates, hub.states[len(hub.states)-2:], ending)
	}
}

// A lease that the hub calls gone gets no further report, and no launch.
func TestRepair_AGoneLeaseWritesNothing(t *testing.T) {
	t.Parallel()
	hub := &repairFake{answers: []func() (string, error){answer("ok")}}
	hub.onReport = func(int) error { return ErrRunGone }
	rec := &launches{}
	require.NoError(t, repairLoop(hub.mock(t), rec).repair(context.Background(), repairRun()))
	assert.Empty(t, rec.runs)
	assert.Equal(t, []string{model.RunPreparing}, hub.states)
}
