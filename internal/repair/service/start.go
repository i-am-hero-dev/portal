package service

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/repair"
	"iamhero.dev/internal/repair/model"
	"iamhero.dev/internal/runner"
	runmodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/secretmark"
	"iamhero.dev/pkg/tenant"
)

// Answers to a runner that asks to start or end a repair run.
const (
	// AnswerOK: start the agent (Start), or the result is stored (Fail).
	AnswerOK = "ok"
	// AnswerRefused: the grant was gone; the result refused is stored and the lane handed over.
	AnswerRefused = "refused"
	// AnswerStale: this lease is no longer the run's (a requeue, a cancel, the run is over).
	// Nothing was written; the runner stops this attempt.
	AnswerStale = "stale_lease"
)

// The reasons stored on a run that may not start, or was not to be made.
const (
	reasonRefused = "the conflict repair may not start: a session or a hold took the task"
	reasonLeft    = "the conflict repair may not start: the pull request left its head"
)

// Start answers the runner that holds the lease of a repair run at epoch and asks, right
// before its launch, whether it may start. Tenant and runner come from the authenticated
// connection. ok only while the pull request is at the run's head and all three writes of
// Authorize hold; repair.ErrRevoked alone
// permits no refusal, because Authorize returns it also for a lease that is not this
// runner's: the conditional write of the result decides which of the two it is. Any
// other error is unsure, and the runner asks again at the same epoch.
func (s *Service) Start(ctx context.Context, tenantID string, runID, runnerID bson.ObjectID, epoch int64) (string, error) {
	r, err := s.repairRun(ctx, tenantID, runID)
	if err != nil {
		return "", err
	}
	// Only the holder of the lease has the head judged: a stale ask writes nothing on the lane.
	holds := r.State == runmodel.RunPreparing && !r.CancelRequested && r.RunnerID != nil && *r.RunnerID == runnerID && r.LeaseEpoch == epoch
	var left bool
	if holds {
		if left, err = s.headLeft(tenant.Set(ctx, tenantID), tenantID, runID); err != nil {
			return "", err
		}
	}
	reason := reasonLeft
	if !left {
		err = s.Authorize(ctx, tenantID, runID, runnerID, epoch)
		if err == nil {
			return AnswerOK, nil
		}
		if !errors.Is(err, repair.ErrRevoked) {
			return "", err
		}
		if !errors.Is(err, errHeadLeft) {
			reason = reasonRefused
		}
	}
	return s.endRun(ctx, tenantID, runID, runnerID, epoch, runmodel.RepairRefused, reason)
}

// headLeft: the pull request left the head before the run's agent was allowed to start (the
// lane is still made). The lane keeps that first, so the head of then is judged, not sent back.
func (s *Service) headLeft(ctx context.Context, tenantID string, runID bson.ObjectID) (bool, error) {
	l, err := s.cfg.Lanes.ByRun(ctx, tenantID, runID)
	if errors.Is(err, repair.ErrNotFound) {
		return false, nil // Authorize answers it
	}
	if err != nil {
		return false, err
	}
	if l.Phase != model.Made {
		return false, nil
	}
	if l.Left {
		return true, nil
	}
	if stale, err := s.stale(ctx, l); err != nil || !stale {
		return false, err
	}
	l.Left = true
	kept, err := s.cfg.Lanes.Move(ctx, l, []string{model.Made}, model.Made)
	if err == nil && !kept {
		err = errors.New("the repair lane moved while its head was judged") // the runner asks again
	}
	return err == nil, err
}

// Fail stores that the repair run ended without a delivery, with reason, under the lease
// of runnerID at epoch, and hands the task over. A stale lease is answered AnswerStale and
// changes nothing.
func (s *Service) Fail(ctx context.Context, tenantID string, runID, runnerID bson.ObjectID, epoch int64, reason string) (string, error) {
	r, err := s.repairRun(ctx, tenantID, runID)
	if err != nil {
		return "", err
	}
	// The reason comes from the runner's errors, which may quote a secret of the run.
	reason = secretmark.Mask(reason, r.SecretMarks)
	answer, err := s.endRun(ctx, tenantID, runID, runnerID, epoch, runmodel.RepairFailed, reason)
	if err != nil || answer == AnswerStale {
		return answer, err
	}
	return AnswerOK, nil
}

// repairRun refuses a run that is not a repair run of tenantID, before any write.
func (s *Service) repairRun(ctx context.Context, tenantID string, runID bson.ObjectID) (*runmodel.Run, error) {
	r, err := s.cfg.Runs.Get(tenant.Set(ctx, tenantID), tenantID, runID)
	if errors.Is(err, runner.ErrRunNotFound) {
		return nil, repair.ErrNotRepair // another tenant's run is not found either
	}
	if err != nil {
		return nil, fmt.Errorf("read the repair run: %w", err)
	}
	if !r.IsRepair() {
		return nil, repair.ErrNotRepair
	}
	return r, nil
}

// endRun writes result once under the current lease, then settles the lane from what is
// stored. When the write matches nothing it reads the run: its own result of an earlier
// try (the answer was lost, or Ended failed) is settled again, anything else is stale and
// is left alone. The result is answered for refused, AnswerStale otherwise.
func (s *Service) endRun(ctx context.Context, tenantID string, runID, runnerID bson.ObjectID, epoch int64, result, reason string) (string, error) {
	ctx = tenant.Set(ctx, tenantID)
	wrote, err := s.cfg.Runs.EndRepair(ctx, tenantID, runID, runnerID, epoch, result, reason, s.now())
	if err != nil {
		return "", err
	}
	r, err := s.cfg.Runs.Get(ctx, tenantID, runID)
	if err != nil {
		return "", fmt.Errorf("read the repair run: %w", err)
	}
	if !wrote && !r.RepairEndedBy(runnerID, epoch, result) {
		return AnswerStale, nil
	}
	if s.cfg.Over != nil { // also on a retry: the try before may have stopped before it
		s.cfg.Over(ctx, r)
	}
	if err := s.Ended(ctx, tenantID, runID); err != nil {
		return "", fmt.Errorf("hand over the repair run: %w", err)
	}
	return result, nil
}
