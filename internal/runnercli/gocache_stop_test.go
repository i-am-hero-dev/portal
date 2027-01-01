package runnercli

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

const (
	warmRunA = "aaaaaaaaaaaaaaaaaaaaaaaa"
	warmRunB = "bbbbbbbbbbbbbbbbbbbbbbbb"
)

// The run has no Codex daemon here: the report that says so is from its start, past the wait.
func TestWarmGivesWay_CodexStartsBeside(t *testing.T) {
	t.Parallel()
	r := newWarmRig(t, false)
	queue := make(chan *proto.Run, 1)
	queue <- &proto.Run{ID: warmRunA, Mode: model.ModeAuto, Pipeline: model.CodexPipeline, LeaseEpoch: 1}
	exited := make(chan string, 1)
	r.l.Hub = hubMock(t, hubScript{
		lease: func(ctx context.Context) (*proto.Run, error) {
			select {
			case run := <-queue:
				return run, nil
			case <-ctx.Done():
				return nil, nil
			}
		},
		report: func(_ context.Context, _ string, rep *proto.Report) (*proto.ReportReply, error) {
			if rep.State == model.RunExited {
				exited <- rep.Error
			}
			return &proto.ReportReply{}, nil
		},
	})
	ctx, cancel := context.WithCancel(context.Background())
	looped := make(chan error, 1)
	go func() { looped <- r.l.Leases(ctx) }()
	select {
	case why := <-exited:
		require.Contains(t, why, "hosted Codex unavailable")
	case <-time.After(5 * time.Second):
		t.Error("the Codex run did not start")
	}
	require.False(t, r.box.ended.Load(), "the warm-up goes on")
	require.Zero(t, r.logged("go cache warm-up stopped"))
	cancel()
	require.NoError(t, <-looped)
}

func TestWarmGivesWay_RunStopsIt(t *testing.T) {
	t.Parallel()
	r := newWarmRig(t, false)
	r.run(warmRunA)
	require.True(t, <-r.before, "the box ended before the run prepares")
	require.True(t, r.l.Work.warmDue.Load(), "still due")
	require.Equal(t, 1, r.logs.FilterMessage("go cache warm-up stopped").FilterFieldKey("by").Len())
}

func TestWarmGivesWay_TwoRunsStopItOnce(t *testing.T) {
	t.Parallel()
	r := newWarmRig(t, false)
	r.run(warmRunA)
	r.run(warmRunB)
	require.True(t, <-r.before)
	require.True(t, <-r.before)
	require.Equal(t, 1, r.logged("go cache warm-up stopped"))
}

func TestWarmGivesWay_BoxStays(t *testing.T) {
	t.Parallel()
	r := newWarmRig(t, true)
	r.l.warmWait = 20 * time.Millisecond
	r.run(warmRunA)
	require.False(t, <-r.before, "the run starts all the same")
	require.Equal(t, 1, r.logged("the container of the go cache warm-up still runs"))
	r.l.wg.Wait()
	r.l.Work.warmDue.Store(true)
	require.False(t, r.l.warmIfDue(context.Background()), "one at a time")
}

func TestWarmGivesWay_ComesAgain(t *testing.T) {
	t.Parallel()
	r := newWarmRig(t, false)
	at := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	r.l.now = func() time.Time { return at }
	r.l.stopWarm("run " + warmRunA).wait()
	ctx := context.Background()

	at = at.Add(warmPause - time.Second)
	require.False(t, r.l.warmIfDue(ctx), "too soon")
	at = at.Add(time.Second)
	r.l.active = 1
	require.False(t, r.l.warmIfDue(ctx), "a run is going")
	r.l.active = 0
	require.True(t, r.l.warmIfDue(ctx))
	require.False(t, r.l.warmIfDue(ctx))
	require.Eventually(t, func() bool { return r.box.began.Load() == 2 }, time.Second, time.Millisecond)
}

func TestWarmGivesWay_RestartStopsIt(t *testing.T) {
	r := newWarmRig(t, false)
	require.NoError(t, os.WriteFile(restartFile(r.l.Cfg.DataDir), nil, 0o600))
	require.ErrorIs(t, r.l.Leases(context.Background()), ErrRestart)
	require.True(t, r.box.ended.Load())
}

// The 4 GB the box holds must not stop the loop from asking for the run that
// would stop it.
func TestWarmGivesWay_ItsMemoryCountsAsFree(t *testing.T) {
	t.Parallel()
	r := newWarmRig(t, false)
	r.l.warm.freeGB = 100
	r.l.Doctor.FreeMemGB = func() (float64, error) { return float64(r.l.Cfg.MinFreeMem()) - 1, nil }
	require.Empty(t, r.l.lowMemory())
	r.l.warm.freeGB = 1
	require.NotEmpty(t, r.l.lowMemory(), "never more than was free before the box")
	r.l.warm.freeGB = 100
	r.l.stopWarm("run " + warmRunA).wait()
	require.NotEmpty(t, r.l.lowMemory())
}
