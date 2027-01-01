package service

import (
	"context"
	"errors"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/repair"
	"iamhero.dev/internal/repair/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// end moves a made or started lane whose run is over to ending; only the caller whose
// write moved it goes on to the hand-over at once, the others find ending at their next look.
func (s *Service) end(ctx context.Context, l *model.Lane) error {
	moved, err := s.cfg.Lanes.Move(ctx, l, []string{model.Made, model.Started}, model.Ending)
	if err != nil || !moved {
		return err
	}
	l.Phase = model.Ending
	return s.handOver(ctx, l)
}

// handOver gives the task back once. The run is over by now, or there never was one. The
// try has a number: it leases the hand-over on the lane, then takes the task from its run,
// so no other run gets a grant while the guard decides and sends back. The decision is
// recorded on the task, and only the newest try can finish the lane, so one that a
// later try took over from changes nothing. A crash or an error leaves the lane ending (or a waiting look): the
// sweep tries again.
func (s *Service) handOver(ctx context.Context, l *model.Lane) error {
	now := s.now()
	mine, err := s.cfg.Lanes.TakeHandoff(ctx, l, now, now.Add(handoffLease))
	if err != nil || !mine {
		return err
	}
	h := taskmodel.RepairHandoff{RunID: l.RunID, Try: l.HandoffTry}
	taken, err := s.cfg.Tasks.HandOffRepair(ctx, l.TaskID, h)
	if err != nil {
		return err
	}
	if !taken {
		return s.notTaken(ctx, l)
	}
	look, err := s.guarded(ctx, l, h)
	if err != nil {
		return err
	}
	if ok, err := s.cfg.Tasks.DecideRepair(ctx, l.TaskID, h); err != nil || !ok {
		return err // a later try has it
	}
	return s.finish(ctx, l, look)
}

// notTaken goes on with a lane whose task the try could not take.
func (s *Service) notTaken(ctx context.Context, l *model.Lane) error {
	t, err := s.cfg.Tasks.FindByID(ctx, l.TaskID)
	switch {
	case errors.Is(err, task.ErrTaskNotFound):
		return s.finish(ctx, l, "") // deleted: nobody to hand it to
	case err != nil:
		return err
	case t.Repair.Decided(l.RunID): // and then a crash: nothing is sent back again
		cur, err := s.cfg.PRs.Current(ctx, lanePR(l))
		if err != nil {
			return err
		}
		if cur.Head == l.Head && !l.Left {
			return s.finish(ctx, l, "")
		}
		return s.finish(ctx, l, cur.Head)
	}
	return repair.ErrBusy // another pull request's run or a later try has the task
}

func lanePR(l *model.Lane) repair.PR {
	return repair.PR{TenantID: l.TenantID, Repo: l.Repo, Number: l.PR, Head: l.Head, TaskID: l.TaskID}
}

// why is what a send-back says.
func why(l *model.Lane) error {
	if l.Why == "" {
		return repair.ErrEnded
	}
	return errx.Conflict(l.Why)
}

// guarded hands the task back to a session only while that is still right: the task is in
// review, not held and not claimed; the pull request is read anew. The same head is sent
// back only while it conflicts and has its ok. look is a head that is to be judged anew: one
// that came since, or that came back after its reservation was dropped for another one.
func (s *Service) guarded(ctx context.Context, l *model.Lane, h taskmodel.RepairHandoff) (look string, err error) {
	t, err := s.cfg.Tasks.FindByID(ctx, l.TaskID)
	if errors.Is(err, task.ErrTaskNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if t.Status != taskmodel.StatusReview || t.HeldBy != nil || t.Claim.ActiveAt(s.now()) {
		return "", nil
	}
	pr := lanePR(l)
	pr.Handoff = h
	cur, err := s.cfg.PRs.Current(ctx, pr)
	if err != nil {
		return "", err
	}
	if cur.Head != pr.Head || l.Left {
		return cur.Head, nil
	}
	if cur.Conflict && cur.Approved {
		return "", s.cfg.PRs.SendBack(ctx, pr, why(l))
	}
	return "", nil
}

// finish moves the lane to done, with look the head still to judge, in one write, so a
// crash does not lose it, and judges it.
func (s *Service) finish(ctx context.Context, l *model.Lane, look string) error {
	done, err := s.cfg.Lanes.Finish(ctx, l, look)
	if err != nil || !done || look == "" {
		return err
	}
	l.Phase, l.Look = model.Done, look
	return s.judge(ctx, l)
}

// judge has the waiting head of a done lane judged, and clears it once that went through.
func (s *Service) judge(ctx context.Context, l *model.Lane) error {
	pr := lanePR(l)
	pr.Head = l.Look
	if err := s.cfg.PRs.Look(ctx, pr); err != nil {
		return err
	}
	return s.cfg.Lanes.Looked(ctx, l)
}

// Recover settles every lane that a run owns or whose new head waits for its judgement: it
// finishes what a crash, a lost answer or a timeout left and starts the watch of live runs
// again. One that fails is logged and tried at the next sweep; the others go on.
func (s *Service) Recover(ctx context.Context) error {
	lanes, err := s.cfg.Lanes.Unsettled(ctx)
	if err != nil {
		return err
	}
	for i := range lanes {
		l := &lanes[i]
		lctx := tenant.Set(ctx, l.TenantID)
		if l.Owned() {
			_, err = s.settle(lctx, l)
		} else {
			err = s.judge(lctx, l)
		}
		if err != nil && !errors.Is(err, repair.ErrBusy) {
			logctx.L(lctx, s.cfg.Logger).Warn("repair: settle a lane", zap.String("repo", l.Repo), zap.Int("pr", l.PR), zap.Error(err))
		}
	}
	return nil
}

// Ended settles the lane of a run at once, for the runner's report that the run is over
// or the watch, instead of at the next sweep.
func (s *Service) Ended(ctx context.Context, tenantID string, runID bson.ObjectID) error {
	l, err := s.cfg.Lanes.ByRun(ctx, tenantID, runID)
	if errors.Is(err, repair.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = s.settle(tenant.Set(ctx, tenantID), l)
	return err
}
