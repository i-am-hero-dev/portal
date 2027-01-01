package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"iamhero.dev/internal/entitlements"
	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
)

const noWorkflowReason = "could not start the run workflow"

// SetEntitlements makes pairing refuse runners past the plan's cap
// (HERO-260). Set by the hub; nil keeps today's no-limit behaviour.
func (s *Service) SetEntitlements(c entitlements.Checker) { s.plan = c }

// SetEntitlements makes queuing a run count against the plan's daily agent
// run allowance (HERO-260). Set by the hub; nil = no limit.
func (s *Runs) SetEntitlements(c RunAllowance) { s.plan = c }

// CountOfPerson counts the person's active runners in all their tenants.
func (s *Service) CountOfPerson(ctx context.Context) (int64, error) {
	return s.cfg.Storage.CountActiveOfPerson(ctx)
}

// checkRunnerPlan refuses a new runner when the plan's cap is reached.
func (s *Service) checkRunnerPlan(ctx context.Context) error {
	if s.plan == nil {
		return nil
	}
	return s.plan.CheckCount(ctx, entitlements.ResourceRunners)
}

// spendRun counts a queued run against the day's allowance. Test runs are
// dummies that never reach an agent, so they are free. The first take-over of a
// session goes on with a run that was counted: it is free too, or the day's last
// session could be stopped for it and then not be opened. Opening the session
// again, by another take-over or a Resume, counts. giveBack returns the use when
// no run came of it; it is never nil.
func (s *Runs) spendRun(ctx context.Context, r *model.Run) (giveBack func(context.Context), err error) {
	free := s.plan == nil || r.Mode == model.ModeTest
	if !free && r.TakeOver {
		opened, err := s.cfg.Runs.OpenedByHand(ctx, r.TenantID, r.TaskID, r.ResumeSession)
		if err != nil {
			return nil, err
		}
		free = !opened
	}
	if free {
		return func(context.Context) {}, nil
	}
	return s.plan.Reserve(ctx, entitlements.QuotaAgentRuns)
}

// endUnwatched ends a run whose workflow did not start. The run was offered to
// the runners while its workflow was starting: the use is given back only when
// none of them had taken it.
func (s *Runs) endUnwatched(ctx context.Context, r *model.Run, giveBack func(context.Context)) {
	if unused, err := s.endQueued(ctx, r, model.RunFailed, noWorkflowReason); err == nil && unused {
		giveBack(context.WithoutCancel(ctx))
		return
	}
	s.end(ctx, r, noWorkflowReason)
}

// notStored reports whether a Create that failed with cause surely left no
// run behind. An insert whose answer was lost may have stored it; then the
// use stays counted, because a runner can still take that run.
func notStored(ctx context.Context, runs runner.RunStorage, r *model.Run, cause error) bool {
	if errors.Is(cause, runner.ErrRunLive) || errors.Is(cause, runner.ErrSlotTaken) {
		return true
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_, err := runs.Get(ctx, r.TenantID, r.ID)
	return errors.Is(err, runner.ErrRunNotFound)
}

// endUnstarted is endUnwatched for a run that is queued outside the hub, where
// nothing was handed out for it yet.
func endUnstarted(ctx context.Context, runs runner.RunStorage, r *model.Run, now time.Time, giveBack func(context.Context)) error {
	failed := endWith(model.RunFailed, noWorkflowReason, now)
	// A runner may have taken the run meanwhile: then the use stays counted.
	unused, err := runs.SetIfQueued(ctx, r.TenantID, r.ID, failed)
	if err == nil && !unused {
		_, err = runs.SetIfLive(ctx, r.TenantID, r.ID, failed)
	}
	if err != nil {
		return fmt.Errorf("end the run without a workflow: %w", err)
	}
	if unused {
		giveBack(context.WithoutCancel(ctx))
	}
	return nil
}
