package runnercli

import (
	"context"
	"errors"
	"fmt"

	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// errStoppedStart: the hub asked a cancel, or the runner shuts down, before the launch.
var errStoppedStart = errors.New("stopped before its start")

// confirmStart is the last check after an ok: nil only for a report that the hub answered
// without a cancel while the attempt still lives. A lost answer is asked again, not for ever.
func (l *Loop) confirmStart(ctx context.Context, r *proto.Run) error {
	within := l.Repair.CheckFor
	if within == 0 {
		within = askRepairFor
	}
	check, done := context.WithTimeout(ctx, within)
	defer done()
	for {
		rep, err := l.Hub.Report(check, r.ID, &proto.Report{State: model.RunPreparing})
		switch {
		case (err == nil && rep.Cancel) || ctx.Err() != nil:
			return errStoppedStart
		case err == nil && check.Err() == nil:
			return nil
		case finalAsk(err):
			return err
		case check.Err() != nil:
			return fmt.Errorf("the start was not confirmed in time: %w", check.Err())
		}
		sleepCtx(check, l.Beat)
	}
}

// cancelAsked asks whether a cancel is why the lease reads as stale: a preparing report
// under the old epoch, which the hub refuses when the run moved on.
func (l *Loop) cancelAsked(r *proto.Run) bool {
	ctx, done := context.WithTimeout(proto.WithLeaseEpoch(context.Background(), r.LeaseEpoch), startFor)
	defer done()
	for {
		rep, err := l.Hub.Report(ctx, r.ID, &proto.Report{State: model.RunPreparing})
		if err == nil {
			return rep.Cancel
		}
		if finalAsk(err) || ctx.Err() != nil {
			l.Log.Info("no word on a cancel of a repair run", zap.String("run", r.ID), zap.Error(err))
			return false
		}
		sleepCtx(ctx, l.Beat)
	}
}

// repairStopped reports a run stopped before its start (a cancel, a shutdown) as exited
// and cleaned on the ordinary report path, so the hub need not wait for its deadline. Its
// own context: the attempt's is over by now.
func (l *Loop) repairStopped(r *proto.Run) error {
	ctx, cancel := context.WithTimeout(proto.WithLeaseEpoch(context.Background(), r.LeaseEpoch), startFor)
	defer cancel()
	code := -1
	for _, rep := range []*proto.Report{{State: model.RunExited, ExitCode: &code, Error: errStoppedStart.Error()}, {State: model.RunCleaned}} {
		if _, err := l.Hub.Report(ctx, r.ID, rep); err != nil {
			return fmt.Errorf("report a stopped repair run: %w", err)
		}
	}
	return nil
}
