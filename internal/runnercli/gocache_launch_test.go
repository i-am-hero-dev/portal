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

// Each kind of run that uses a box waits for the warm-up box: the line about a box
// that still runs is written only by that wait.
func TestWarmGivesWay_EveryLaunchWaits(t *testing.T) {
	t.Parallel()
	for name, run := range map[string]proto.Run{
		"ordinary": {Mode: model.ModeHandsOn},
		"hosted":   {Mode: model.ModeAuto, Pipeline: keeperPipeline},
		"repair": {Mode: model.ModeAuto, Pipeline: model.RepairPipeline,
			Repair: &model.RepairRun{Repo: "acme/shop", PR: 7, Branch: "hero/DEMO-1", Head: "abc123"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newWarmRig(t, true)
			r.l.warmWait = 20 * time.Millisecond
			run.ID, run.LeaseEpoch = warmRunA, 1
			r.l.start(context.Background(), &run)
			require.Eventually(t, func() bool {
				return r.logged("the container of the go cache warm-up still runs") == 1
			}, 5*time.Second, time.Millisecond)
		})
	}
}

// The lease is held before and during the wait, and the run goes on only after the box.
func TestWarmGivesWay_LeaseHeldWhileItWaits(t *testing.T) {
	t.Parallel()
	r := newWarmRig(t, true)
	r.l.Beat, r.l.warmWait = time.Millisecond, time.Minute
	hub := &repairFake{answers: []func() (string, error){answer("ok")}}
	r.l.Hub = hub.mock(t)
	wait := r.l.makeRoom(context.Background(), &proto.Run{ID: warmRunA, LeaseEpoch: 1})
	done := make(chan struct{})
	go func() { defer close(done); wait() }()
	beats := func() int { hub.mu.Lock(); defer hub.mu.Unlock(); return hub.beats }
	require.Eventually(t, func() bool { return beats() > 2 }, time.Second, time.Millisecond)
	select {
	case <-done:
		t.Fatal("the run went on beside the box")
	default:
	}
	r.box.release <- struct{}{} // a swap that began ends
	<-done
}

// Not parallel, like the test above: the restart request is one file for the whole package.
func TestWarmGivesWay_RestartWhileARunIsGoing(t *testing.T) {
	r := newWarmRig(t, false)
	r.l.active = 1
	require.NoError(t, os.WriteFile(restartFile(r.l.Cfg.DataDir), nil, 0o600))
	t.Cleanup(func() { _ = os.Remove(restartFile(r.l.Cfg.DataDir)) }) //nolint:errcheck // a test file
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.l.Leases(ctx) }()
	require.Eventually(t, r.box.ended.Load, time.Second, time.Millisecond)
	cancel()
	<-done
}
