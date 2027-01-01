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
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

// RunnerCheck says whether a runner is still not revoked (the runner
// storage).
type RunnerCheck interface {
	IsActive(ctx context.Context, id bson.ObjectID) (bool, error)
	// FindActive lists the caller's runners that are not revoked.
	FindActive(ctx context.Context) ([]*model.Runner, error)
	// AskedForWork notes when the runner last asked for work.
	AskedForWork(ctx context.Context, id bson.ObjectID, at time.Time) error
}

// noteAsked lets a run that nobody took say when its machine last asked for work. It
// does not hold up the work: without the note only that reason says less.
func (s *Runs) noteAsked(ctx context.Context, rn *model.Runner) {
	if s.runners == nil {
		return
	}
	if err := s.runners.AskedForWork(ctx, rn.ID, s.timeFn()); err != nil {
		logctx.L(ctx, s.cfg.Log).Warn("note that a runner asked for work", zap.String("runner", rn.ID.Hex()), zap.Error(err))
	}
}

// SetRunnerCheck makes a lease re-check its runner while it long-polls:
// a runner revoked during the 25 s poll gets no run, token or endpoint key
// (HERO-156 review).
func (s *Runs) SetRunnerCheck(c RunnerCheck) { s.runners = c }

// stillActive returns runner.ErrInvalidToken when rn was revoked since its
// request was authenticated.
func (s *Runs) stillActive(ctx context.Context, rn *model.Runner) error {
	if s.runners == nil {
		return nil
	}
	ok, err := s.runners.IsActive(ctx, rn.ID)
	if err != nil {
		return err
	}
	if !ok {
		return runner.ErrInvalidToken
	}
	return nil
}

// isRefusal: the task refuses the run for a reason the owner can act on
// (not found, not startable); anything else is a passing failure that
// must not end a queued run for good.
func isRefusal(err error) bool {
	var xe *errx.Error
	return errors.As(err, &xe) && xe.Kind() != errx.KindInternal
}

// endQueued ends a run only while it is still queued, so a run another
// runner just leased is never cancelled or failed by mistake. It reports
// whether it ended it.
func (s *Runs) endQueued(ctx context.Context, r *model.Run, state, reason string) (bool, error) {
	ok, err := s.cfg.Runs.SetIfQueued(ctx, r.TenantID, r.ID, bson.D{
		{Key: "state", Value: state}, {Key: reasonField, Value: reason}, {Key: "updatedAt", Value: s.timeFn()},
	})
	if err != nil {
		logctx.L(ctx, s.cfg.Log).Error("end queued run", zap.String("run", r.ID.Hex()), zap.Error(err))
		return false, err
	}
	if !ok {
		return false, nil
	}
	r.State, r.Reason = state, reason
	s.revokeToken(ctx, r) // nothing issued yet, but a racing lease may have: idempotent
	s.signal(ctx, r)
	return true, nil
}

// claimGrace: a session may claim shortly after the run record was last
// written (the record of an exited run stops at its exit).
const claimGrace = time.Minute

// ownClaim: the claim was taken while the resumed run lived.
func ownClaim(c *taskmodel.Claim, r *model.Run) bool {
	if r == nil || r.ClaimFrom == nil || r.ClaimTo == nil {
		return false
	}
	return !c.ClaimedAt.Before(*r.ClaimFrom) && !c.ClaimedAt.After(r.ClaimTo.Add(claimGrace))
}

// resumable checks what a resume or take-over needs of the run it
// continues: its machine still paired, and the claim window recorded.
func (s *Runs) resumable(ctx context.Context, prev, next *model.Run) error {
	if s.runners != nil {
		ok, err := s.runners.IsActive(ctx, *prev.RunnerID)
		if err != nil {
			return err
		}
		if !ok {
			return errx.Validation("the machine of that run was revoked: its session is gone with it")
		}
	}
	from, to := prev.CreatedAt, prev.UpdatedAt
	next.ClaimFrom, next.ClaimTo = &from, &to
	return nil
}
