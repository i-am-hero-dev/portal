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
	r, err := s.cfg.Runs.Get(ctx, tenant.MustGet(ctx), id)
	if err != nil {
		return err
	}
	if r.TaskID.Hex() != taskID {
		return runner.ErrRunNotFound // the run belongs to another task than the URL says
	}
	return s.stopRun(ctx, r)
}

// StopOrchestrator stops an orchestrator run. Its goal may be closed, moved or
// deleted by now, so the task is not asked; the caller checked the project.
func (s *Runs) StopOrchestrator(ctx context.Context, id bson.ObjectID) error {
	r, err := s.cfg.Runs.Get(ctx, tenant.MustGet(ctx), id)
	if err != nil {
		return err
	}
	if r.Orchestrator == nil {
		return runner.ErrRunNotFound
	}
	return s.stopRun(ctx, r)
}

func (s *Runs) stopRun(ctx context.Context, r *model.Run) error {
	if err := requireRunOwner(ctx, r); err != nil {
		return err
	}
	if r.State == model.RunOffline {
		return s.stopOffline(ctx, r)
	}
	if r.State == model.RunQueued {
		ended, qerr := s.endQueued(ctx, r, model.RunCancelled, "stopped before a machine took it")
		if qerr != nil || ended {
			return qerr
		}
		// A runner took it meanwhile: ask that runner to stop it.
	}
	ok, err := s.cfg.Runs.StopLive(ctx, r.TenantID, r.ID, s.timeFn())
	if err != nil {
		return err
	}
	if !ok {
		return s.whyNotStopped(ctx, r)
	}
	s.changed(r) // "stopping" shows at once on open pages
	return nil
}

// whyNotStopped names what refused the stop, as the run is now: it can have
// changed since it was read.
func (s *Runs) whyNotStopped(ctx context.Context, r *model.Run) error {
	now, err := s.cfg.Runs.Get(ctx, r.TenantID, r.ID)
	if err != nil {
		return err
	}
	if model.IsLive(now.State) {
		return errx.Conflict("The agent of this run has already ended. The run closes by itself within 3 minutes")
	}
	return errx.Conflict("this run is already over")
}

// No runner can acknowledge cancellation after the hub fenced the session.
func (s *Runs) stopOffline(ctx context.Context, r *model.Run) error {
	set := bson.D{{Key: "state", Value: model.RunCancelled}, {Key: reasonField, Value: "stopped while runner offline"}, {Key: "updatedAt", Value: s.timeFn()}}
	if r.TokenState == model.TokenIssued && s.tokens != nil {
		if err := s.tokens.RevokeRun(ctx, r.TenantID, r.ID.Hex()); err != nil {
			return err
		}
		set = append(set, bson.E{Key: "tokenState", Value: model.TokenRevoked})
	}
	changed, err := s.cfg.Runs.SetIfOffline(ctx, r, set)
	if err != nil {
		return err
	}
	if !changed {
		return errx.Conflict("the offline run changed; refresh and try again")
	}
	r.State = model.RunCancelled
	s.releaseRunClaim(ctx, r)
	s.signal(ctx, r)
	return nil
}
