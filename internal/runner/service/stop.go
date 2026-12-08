package service

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// Stop cancels a queued run or asks a leased one to stop.
func (s *Runs) Stop(ctx context.Context, taskID, runID string) error {
	id, err := bson.ObjectIDFromHex(runID)
	if err != nil {
		return runner.ErrRunNotFound
	}
	// The task lookup applies the caller's area scope: a token limited to
	// other areas cannot stop a run through a task it may not see.
	if _, err = s.cfg.Tasks.GetByID(ctx, taskID); err != nil {
		return err
	}
	tid := tenant.MustGet(ctx)
	r, err := s.cfg.Runs.Get(ctx, tid, id)
	if err != nil {
		return err
	}
	if r.TaskID.Hex() != taskID {
		return runner.ErrRunNotFound // the run belongs to another task than the URL says
	}
	if r.State == model.RunQueued {
		ended, qerr := s.endQueued(ctx, r, model.RunCancelled, "stopped before a machine took it")
		if qerr != nil || ended {
			return qerr
		}
		// A runner took it meanwhile: ask that runner to stop it.
	}
	ok, err := s.cfg.Runs.SetIfLive(ctx, tid, id, bson.D{{Key: "cancelRequested", Value: true}, {Key: "updatedAt", Value: s.timeFn()}})
	if err != nil {
		return err
	}
	if !ok {
		return errx.Conflict("this run is already over")
	}
	s.changed(r) // "stopping" shows at once on open pages (HERO-160 review)
	return nil
}
