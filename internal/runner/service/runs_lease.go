package service

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
)

// Lease hands the runner the oldest queued run of its tenant, waiting up
// to wait for one (long poll). The claim rule is checked again here: the
// task may have been claimed since the run was queued, and then the run
// fails with the reason instead of running next to that session.
func (s *Runs) Lease(ctx context.Context, rn *model.Runner, wait time.Duration) (*model.Run, error) {
	if s.isStopping() {
		return nil, runner.ErrRunNotFound
	}
	s.startQueueDue(ctx, rn)
	deadline := time.Now().Add(wait)
	for {
		r, err := s.leaseOnce(ctx, rn)
		if !errors.Is(err, runner.ErrRunNotFound) || time.Now().After(deadline) {
			return r, err
		}
		select {
		case <-ctx.Done():
			return nil, runner.ErrRunNotFound
		case <-s.stopping: // nil (never ready) unless the hub wired it
			return nil, runner.ErrRunNotFound
		case <-time.After(s.pollEvery):
		}
	}
}

// isStopping reports whether the hub has started to shut down.
func (s *Runs) isStopping() bool {
	select {
	case <-s.stopping: // nil (never ready) unless the hub wired it
		return true
	default:
		return false
	}
}

func (s *Runs) leaseOnce(ctx context.Context, rn *model.Runner) (*model.Run, error) {
	for {
		// A queued run is not handed to a runner once shutdown has started: the
		// run would be claimed by a hub that is going away.
		if s.isStopping() {
			return nil, runner.ErrRunNotFound
		}
		q, err := s.cfg.Runs.OldestQueued(ctx, rn.TenantID, rn.ID, rn.Status.Modes, model.RunnerPipelines(rn))
		if err != nil {
			return nil, err
		}
		if err = s.stillActive(ctx, rn); err != nil {
			return nil, err
		}
		t, err := s.cfg.Tasks.GetByID(ctx, q.TaskID.Hex())
		if err == nil {
			err = s.startable(ctx, t, q)
		}
		if err != nil {
			if !isRefusal(err) {
				return nil, err // the database hiccuped: the run stays queued
			}
			if _, eerr := s.endQueued(ctx, q, model.RunFailed, "not started: "+err.Error()); eerr != nil {
				return nil, eerr
			}
			continue // look at the next queued run
		}
		r, err := s.cfg.Runs.Lease(ctx, rn.TenantID, q.ID, rn.ID, rn.Name, s.timeFn())
		if errors.Is(err, runner.ErrRunNotFound) {
			continue // another runner took it a moment ago
		}
		if err != nil {
			return nil, err
		}
		if err := s.stillActive(ctx, rn); err != nil {
			s.end(ctx, r, model.RunFailed, "the runner was revoked")
			return nil, err
		}
		s.issueToken(ctx, r, t)
		s.attachEndpoint(ctx, r, t)
		s.signal(ctx, r)
		return r, nil
	}
}

// end moves a live run to a final state with a reason, and tells its
// workflow. Failures are logged: the workflow's own deadline still ends it.
func (s *Runs) end(ctx context.Context, r *model.Run, state, reason string) {
	set := bson.D{{Key: "state", Value: state}, {Key: "reason", Value: reason}, {Key: "updatedAt", Value: s.timeFn()}}
	ok, err := s.cfg.Runs.SetIfLive(ctx, r.TenantID, r.ID, set)
	if err != nil {
		s.cfg.Log.Error("end run", zap.String("run", r.ID.Hex()), zap.Error(err))
		return
	}
	if !ok {
		return // ended already: whoever ended it revoked and released (HERO-288 review)
	}
	r.State, r.Reason = state, reason
	s.revokeToken(ctx, r)
	s.signal(ctx, r)
}
