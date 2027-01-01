package runnercli

import (
	"context"

	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// makeRoom stops the warm-up for a run that needs a box and returns the wait for it, which the
// run calls in its own goroutine. A Codex session uses no box.
func (l *Loop) makeRoom(ctx context.Context, r *proto.Run) (wait func()) {
	if r.Mode == model.ModeAuto && r.Pipeline == model.CodexPipeline {
		return func() {}
	}
	stopped := l.stopWarm("run " + r.ID)
	return func() {
		if stopped.deadline.IsZero() {
			return // the warm-up ended meanwhile
		}
		// The reports share the limit of the wait: one that hangs must not lengthen it.
		rctx, cancel := context.WithDeadline(ctx, stopped.deadline)
		defer cancel()
		stop := l.holdLease(rctx, r)
		defer stop()
		stopped.wait()
	}
}

// holdLease reports "preparing" now and every beat, beside the wait for the box, which may be
// longer than the hub waits for a leased run's first report. What the hub answers, a cancel too,
// is read by the run's own reports after the wait. stop cancels a report in flight and joins it.
func (l *Loop) holdLease(ctx context.Context, r *proto.Run) (stop func()) {
	if r.LeaseEpoch > 0 {
		ctx = proto.WithLeaseEpoch(ctx, r.LeaseEpoch)
	}
	ctx, cancel := context.WithCancel(ctx)
	beat := func() {
		if ctx.Err() != nil {
			return
		}
		if _, err := l.Hub.Report(ctx, r.ID, &proto.Report{State: model.RunPreparing}); err != nil && ctx.Err() == nil {
			l.Log.Warn("heartbeat while the warm-up ends", zap.String("run", r.ID), zap.Error(err))
		}
	}
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		beat()
		stopBeats := l.beating(beat)
		defer stopBeats()
		<-ctx.Done()
	}()
	return func() { cancel(); <-ended }
}
