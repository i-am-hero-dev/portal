package runnercli

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/utc"
)

// warmBoxFake is a warm-up box: it goes on until it is stopped or released.
type warmBoxFake struct {
	began   atomic.Int32
	ended   atomic.Bool
	release chan struct{}
	stays   bool // it does not end when stopped
}

func (b *warmBoxFake) warm(ctx context.Context) []MirrorResult {
	b.began.Add(1)
	b.ended.Store(false)
	stop := ctx.Done()
	if b.stays {
		stop = nil
	}
	select {
	case <-stop:
	case <-b.release:
	}
	b.ended.Store(true)
	return nil
}

type warmRig struct {
	l      *Loop
	box    *warmBoxFake
	logs   *observer.ObservedLogs
	before chan bool // per prepared run: had the box ended
}

// newWarmRig is a loop with a warm-up going and a hub that lets repair runs start.
func newWarmRig(t *testing.T, stays bool) *warmRig {
	t.Helper()
	core, logs := observer.New(zap.InfoLevel)
	cfg := &Config{DataDir: t.TempDir(), MaxRuns: 4}
	r := &warmRig{box: &warmBoxFake{release: make(chan struct{}), stays: stays}, logs: logs, before: make(chan bool, 4)}
	hub := &repairFake{answers: []func() (string, error){answer("ok")}}
	r.l = &Loop{Cfg: cfg, Log: zap.New(core), Hub: hub.mock(t), Beat: time.Minute, Doctor: fakeDoctor(100, nil),
		Work:        &Workspace{Cfg: cfg, Reg: NewRegistry(cfg.DataDir), Now: utc.Now},
		WarmGoCache: r.box.warm,
		Repair: RepairHooks{
			Prepare: func(context.Context, *proto.Run) error { r.before <- r.box.ended.Load(); return nil },
			Launch:  (&launches{}).launch,
		}}
	t.Cleanup(func() {
		r.l.mu.Lock()
		w := r.l.warm
		r.l.mu.Unlock()
		close(r.box.release)
		r.l.stopWarm("test")
		if w != nil {
			<-w.done // it stores the pause: before the temporary folder goes
		}
		r.l.wg.Wait()
	})
	r.l.Work.warmDue.Store(true)
	require.True(t, r.l.warmIfDue(context.Background()))
	require.Eventually(t, func() bool { return r.box.began.Load() == 1 }, time.Second, time.Millisecond)
	return r
}

func (r *warmRig) run(id string) {
	r.l.start(context.Background(), &proto.Run{ID: id, Mode: model.ModeAuto, Pipeline: model.RepairPipeline,
		LeaseEpoch: 1,
		Repair:     &model.RepairRun{Repo: "acme/shop", PR: 7, Branch: "hero/DEMO-1", Head: "abc123"}})
}

func (r *warmRig) logged(msg string) int { return r.logs.FilterMessage(msg).Len() }
