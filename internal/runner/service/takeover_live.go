package service

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// takeOverLive asks a live agent run to stop and marks it for a take-over
// (HERO-224). The take-over cannot be queued now: a task has one live run
// at a time, and the session file reaches the owner's Claude folder only
// after the VM is down. So the hub queues it when the runner reports the
// run cleaned (see takeOverOnClean).
func (s *Runs) takeOverLive(ctx context.Context, prev *model.Run, profile string) error {
	if prev.CancelRequested && !prev.TakeOverAfter {
		return errx.Conflict("this run is already stopping: take it over once it has ended")
	}
	// The runner must still be paired: its session goes with it otherwise.
	var probe model.Run
	if err := s.resumable(ctx, prev, &probe); err != nil {
		return err
	}
	ok, err := s.cfg.Runs.SetIfLive(ctx, tenant.MustGet(ctx), prev.ID, bson.D{
		{Key: "cancelRequested", Value: true},
		{Key: "takeOverAfter", Value: true},
		{Key: "profile", Value: profile}, // the login the queued take-over will use
		{Key: "updatedAt", Value: s.timeFn()},
	})
	if err != nil {
		return err
	}
	if !ok {
		return errx.Conflict("this run has just ended: take it over again")
	}
	s.changed(prev) // "stopping for take-over" shows at once on open pages
	return nil
}

// takeOverOnClean queues the take-over of r once the runner is done with
// it (cleaned: the VM is down, the session is copied, the clone made safe).
// A failure is logged, not returned: the runner's report itself succeeded,
// and the owner can still press Take over on the ended run.
func (s *Runs) takeOverOnClean(ctx context.Context, prevState string, r *model.Run) {
	if !r.TakeOverAfter || r.State != model.RunCleaned || prevState == model.RunCleaned {
		return
	}
	if _, err := s.queueTakeOver(ctx, r.TaskID.Hex(), r, r.Profile); err != nil {
		s.cfg.Log.Warn("take over after the agent stopped", zap.String("run", r.ID.Hex()), zap.Error(err))
	}
}
