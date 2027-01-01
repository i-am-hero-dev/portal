package runnercli

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
)

// What the hello says about test jobs. A lane that is only busy holds nothing back.
func TestTestsHeld(t *testing.T) {
	// The restart request lies next to the config: the other tests share that folder.
	t.Setenv("IAMHERO_RUNNER_CONFIG", filepath.Join(t.TempDir(), "runner.json"))
	l, free := jobLoop(t, trainOf(), ""), 100.0
	l.Doctor.FreeGB = func(string) (float64, error) { return free, nil }
	l.Cfg.MinFreeGB = 20
	assert.Empty(t, l.testsHeld())
	free = 19
	assert.Equal(t, model.HeldByDisk, l.testsHeld())
	free = 100
	l.testsStuck.Add(1)
	assert.Equal(t, model.HeldByJob, l.testsHeld())
	l.testsStuck.Add(-1)
	require.NoError(t, RequestRestart(l.Cfg.DataDir))
	assert.Equal(t, model.HeldByRestart, l.testsHeld())
}

func TestServe_TheHelloSaysWhyTestJobsAreHeld(t *testing.T) {
	for on, want := range map[bool]string{true: model.HeldByDisk, false: ""} {
		h := &fakeHub{err: ErrRevoked}
		cfg := &Config{DataDir: t.TempDir(), MaxRuns: 1, MinFreeGB: 100, TestJobs: on}
		require.ErrorIs(t, Serve(context.Background(), h.mock(t), "v", cfg, fakeDoctor(50, nil), zap.NewNop()), ErrRevoked)
		require.NotNil(t, h.said.Load())
		assert.Equal(t, want, h.said.Load().TestsHeld)
	}
}

// What a crashed runner left cannot be ended.
func TestTestsHeld_ByWhatAnEarlierRunnerLeft(t *testing.T) {
	l := jobLoop(t, trainOf(), "")
	require.NoError(t, os.WriteFile(filepath.Join(l.Cfg.DataDir, testsDir), []byte("no folder"), 0o600))
	stop := runTrain(t, l)
	waitUntil(t, func() bool { return l.testsHeld() == model.HeldByJob }, "it says so")
	stop()
	assert.Empty(t, l.testsHeld())
}

// The end of an attempt hangs: no new job is taken, and given back, until it is over.
func TestTestLane_OneThatHangsHoldsTheNextBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var stuck atomic.Int32
		lane := &testLane{stop: func(error) {}, done: make(chan struct{})}
		assert.False(t, lane.gone(t.Context(), &stuck, zap.NewNop()))
		assert.EqualValues(t, 1, stuck.Load())
		time.Sleep(time.Hour)
		assert.EqualValues(t, 1, stuck.Load())
		close(lane.done)
		synctest.Wait()
		assert.Zero(t, stuck.Load())
		assert.True(t, lane.gone(t.Context(), &stuck, zap.NewNop()))
	})
}
