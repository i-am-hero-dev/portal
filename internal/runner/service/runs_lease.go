package service

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/logctx"
)

// Availability says whether a task is a next action now (gtd engine: not
// deferred, no open dependencies, no paused context). The hub implements
// it with the gtd snapshot.
type Availability interface {
	Available(ctx context.Context, t *taskmodel.Task) (bool, error)
}

// Lease hands the runner the first queued run in line of its tenant, waiting up
// to wait for one (long poll). The claim rule is checked again here: the
// task may have been claimed since the run was queued, and then the run
// fails with the reason instead of running next to that session.
func (s *Runs) Lease(ctx context.Context, rn *model.Runner, wait time.Duration, codexOnly bool) (*model.Run, error) {
	if s.isStopping() {
		return nil, runner.ErrRunNotFound
	}
	s.noteAsked(ctx, rn)
	s.startQueueDue(ctx, rn)
	deadline := time.Now().Add(wait)
	// Runs whose login is at its limit here stay queued, and are judged once per request.
	var held []bson.ObjectID
	for {
		r, err := s.leaseOnce(ctx, rn, &held, codexOnly)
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

func (s *Runs) leaseOnce(ctx context.Context, rn *model.Runner, held *[]bson.ObjectID, codexOnly bool) (*model.Run, error) {
	modes, pipelines, can := model.LeaseFilter(rn, codexOnly)
	if !can {
		return nil, runner.ErrRunNotFound
	}
	for {
		// A queued run is not handed to a runner once shutdown has started: the
		// run would be claimed by a hub that is going away.
		if s.isStopping() {
			return nil, runner.ErrRunNotFound
		}
		q, err := s.cfg.Runs.OldestQueued(ctx, rn.TenantID, rn.Owner(), rn.ID, modes, pipelines, rn.Status.Danger, rn.Status.Orchestrates, *held...)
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
		if err == nil {
			err = s.leasable(ctx, rn, q)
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
		wait, err := s.holdAtLimit(ctx, rn, q, t.ProjectID)
		if err != nil {
			return nil, err
		}
		if wait {
			*held = append(*held, q.ID)
			continue
		}
		// Before the lease: a failed read leaves the review in the queue.
		data, fresh, err := s.freshCommitReview(ctx, q, t)
		if err != nil {
			return nil, err
		}
		r, err := s.cfg.Runs.Lease(ctx, rn.TenantID, q.ID, rn.ID, rn.Name, t.Round(), s.timeFn())
		if errors.Is(err, runner.ErrRunNotFound) {
			continue // another runner took it a moment ago
		}
		if err != nil {
			return nil, err
		}
		if err := s.stillActive(ctx, rn); err != nil {
			s.end(ctx, r, "the runner was revoked")
			return nil, err
		}
		if r.Review != nil {
			r.Title, r.TaskData = t.Title, taskText(t) // as it is now; the run has no iamhero tools
		}
		r.ReviewRound = s.roundOf(ctx, r)
		if fresh {
			r.TaskData = data
		}
		s.issueToken(ctx, r, t)
		s.attachEndpoint(ctx, r, t)
		s.markSecrets(ctx, r)
		s.signal(ctx, r)
		return r, nil
	}
}

// end fails a live run with a reason, and tells its workflow. Failures are logged: the workflow's own deadline still ends it.
func (s *Runs) end(ctx context.Context, r *model.Run, reason string) {
	set := endWith(model.RunFailed, reason, s.timeFn())
	ok, err := s.cfg.Runs.SetIfLive(ctx, r.TenantID, r.ID, set)
	if err != nil {
		logctx.L(ctx, s.cfg.Log).Error("end run", zap.String("run", r.ID.Hex()), zap.Error(err))
		return
	}
	if !ok {
		return // ended already: whoever ended it revoked and released (HERO-288 review)
	}
	r.State, r.Reason = model.RunFailed, reason
	s.revokeToken(ctx, r)
	s.signal(ctx, r)
}
