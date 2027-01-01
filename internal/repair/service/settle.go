package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	orchmodel "iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/repair"
	"iamhero.dev/internal/repair/model"
	"iamhero.dev/internal/runner"
	runmodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// settle brings the lane as far as it can go from what is stored now. owned: the run
// still owns it (reserved, made or started).
func (s *Service) settle(ctx context.Context, l *model.Lane) (bool, error) {
	if l.Phase == model.Reserved || l.Phase == model.Made {
		// A task deleted before its run started: nobody waits for the run, so it is
		// treated as past its deadline (cancelled, or dropped before it is made).
		if _, err := s.cfg.Tasks.FindByID(ctx, l.TaskID); errors.Is(err, task.ErrTaskNotFound) {
			l.Deadline = s.now()
		} else if err != nil {
			return false, err
		}
	}
	switch l.Phase {
	case model.Reserved:
		return s.make(ctx, l)
	case model.Made, model.Started:
		return s.watchOrEnd(ctx, l)
	case model.Ending:
		return false, s.handOver(ctx, l)
	}
	return false, nil
}

// again reads the lane once more after another actor moved it, and settles that.
func (s *Service) again(ctx context.Context, l *model.Lane) (bool, error) {
	now, err := s.cfg.Lanes.ByRun(ctx, l.TenantID, l.RunID)
	if errors.Is(err, repair.ErrNotFound) {
		return false, nil // a newer run owns the lane
	}
	if err != nil {
		return false, err
	}
	return s.settle(ctx, now)
}

// make gets the run its grant on the task, registers it as the project's work and moves
// the lane to made; only then is the run inserted (watchOrEnd), so no runner can take a run
// whose lane is not made. A reservation past its deadline, or whose task a session or a
// hold took, or whose head the pull request has left, is dropped; one whose task another pull request's run has waits.
func (s *Service) make(ctx context.Context, l *model.Lane) (bool, error) {
	if !s.now().Before(l.Deadline) {
		return s.drop(ctx, l)
	}
	if stale, err := s.stale(ctx, l); err != nil {
		return false, err // unsure: the sweep asks again until the deadline
	} else if stale {
		l.Left = true
		return s.drop(ctx, l)
	}
	switch granted, wait, err := s.grant(ctx, l); {
	case err != nil:
		return false, err
	case wait:
		return true, nil
	case !granted:
		return s.drop(ctx, l)
	}
	own := &orchmodel.Run{ProjectID: l.ProjectID, RunID: l.RunID, Role: orchmodel.RoleExecutor, TaskKey: l.TaskKey, TaskID: l.TaskID, At: l.At}
	if err := s.cfg.Own.AddRun(ctx, own); err != nil {
		return false, fmt.Errorf("register the repair run for the budget: %w", err)
	}
	made, err := s.cfg.Lanes.Move(ctx, l, []string{model.Reserved}, model.Made)
	if err != nil {
		return false, err
	}
	if !made {
		return s.again(ctx, l)
	}
	l.Phase = model.Made
	return s.watchOrEnd(ctx, l)
}

// stale: the pull request has left the head that the lane was won for. The look read the
// head before it won the lane, and the sweep may come minutes later.
func (s *Service) stale(ctx context.Context, l *model.Lane) (bool, error) {
	cur, err := s.cfg.PRs.Current(ctx, lanePR(l))
	if err != nil {
		return false, err
	}
	return cur.Head != l.Head, nil
}

// grant asks for the run's right to start; a second caller finds the one that is there.
// wait: another run has the task, or had it a moment ago.
func (s *Service) grant(ctx context.Context, l *model.Lane) (granted, wait bool, err error) {
	if granted, err = s.cfg.Tasks.GrantRepair(ctx, l.TaskID, l.RunID, s.now()); granted || err != nil {
		return granted, false, err
	}
	t, err := s.cfg.Tasks.FindByID(ctx, l.TaskID)
	if err != nil {
		return false, false, err
	}
	switch {
	case t.Repair.Holds(l.RunID):
		return true, false, nil
	case t.Repair.Had(l.RunID): // a claim or a hold took it away
		return false, false, nil
	}
	return false, t.Repair.Busy() || t.Status == taskmodel.StatusReview && t.HeldBy == nil && !t.Claim.ActiveAt(s.now()), nil
}

// drop ends a reservation that gets no run and gives its run of the day back in the same
// write, which also keeps l.Left.
func (s *Service) drop(ctx context.Context, l *model.Lane) (bool, error) {
	dropped, err := s.cfg.Lanes.Drop(ctx, l)
	if err != nil {
		return false, err
	}
	if !dropped {
		return s.again(ctx, l)
	}
	if err = s.cfg.Own.DropRun(ctx, l.RunID); err != nil {
		return false, err // the sweep goes on from ending; the row costs nothing
	}
	l.Phase = model.Ending
	return false, s.handOver(ctx, l)
}

// watchOrEnd looks at the run of a made or started lane. A missing one is inserted until
// the deadline; past it, a terminal run takes its id first, so a creator that inserts late
// finds the id taken. A queued one past its deadline is cancelled, and one that a runner
// took meanwhile is watched (the lease wins). One that is over ends the lane.
func (s *Service) watchOrEnd(ctx context.Context, l *model.Lane) (bool, error) {
	run, err := s.cfg.Runs.Get(ctx, l.TenantID, l.RunID)
	if errors.Is(err, runner.ErrRunNotFound) {
		if l.Phase == model.Made && s.now().Before(l.Deadline) {
			return s.insert(ctx, l)
		}
		if run, err = s.claimID(ctx, l, false); err != nil {
			return false, err
		}
	}
	if err != nil {
		return false, err // unsure: never end on it
	}
	if run.State == runmodel.RunQueued && !s.now().Before(l.Deadline) {
		if run, err = s.cancel(ctx, l, "the conflict repair did not start in time"); err != nil {
			return false, err
		}
	}
	if run.Live {
		return true, s.cfg.Watch(ctx, l.TenantID, l.RunID)
	}
	l.Left = l.Left || run.Repair != nil && run.Repair.Left
	return false, s.end(ctx, l)
}

// claimID inserts a terminal run under the lane's id and returns the run that holds the id
// then: that one, or the creator's that came first. left: the pull request left the head.
func (s *Service) claimID(ctx context.Context, l *model.Lane, left bool) (*runmodel.Run, error) {
	tomb := &runmodel.Run{ID: l.RunID, TenantID: l.TenantID, TaskID: l.TaskID, State: runmodel.RunFailed, Mode: runmodel.ModeAuto, CreatedAt: s.now()}
	if left {
		tomb.Repair = &runmodel.RepairRun{Left: true}
	}
	if err := s.cfg.Runs.Create(ctx, tomb); err != nil {
		if run, gerr := s.cfg.Runs.Get(ctx, l.TenantID, l.RunID); gerr == nil {
			return run, nil
		}
		return nil, fmt.Errorf("end a repair run that was never made: %w", err)
	}
	return tomb, nil
}

// insert makes the run with the lane's id and watches it. A lost answer, or a run that
// another caller inserted, is found by the id and settled like any other. The head is read
// after the build, right before the insert: when the pull request has left it, see supersede.
func (s *Service) insert(ctx context.Context, l *model.Lane) (bool, error) {
	r, err := s.cfg.Build(ctx, l)
	if stale, serr := s.stale(ctx, l); serr != nil {
		return false, serr
	} else if stale {
		if err = s.supersede(ctx, l); err != nil {
			return false, err
		}
		return s.again(ctx, l)
	}
	if err != nil {
		return false, fmt.Errorf("build the repair run: %w", err)
	}
	r.ID, r.TenantID, r.TaskID, r.State = l.RunID, l.TenantID, l.TaskID, runmodel.RunQueued
	// What the run repairs comes from the lane, never from Build: only a runner that lists
	// the repair pipeline gets it, and it gets the head that was approved.
	r.Mode, r.Pipeline = runmodel.ModeAuto, runmodel.RepairPipeline
	r.Repair = &runmodel.RepairRun{Repo: strings.ToLower(l.Repo), PR: l.PR, Branch: "hero/" + l.TaskKey, Head: l.Head}
	if err = s.cfg.Runs.Create(ctx, r); err != nil {
		if _, gerr := s.cfg.Runs.Get(ctx, l.TenantID, l.RunID); gerr != nil {
			return false, fmt.Errorf("insert the repair run: %w", err)
		}
	}
	return s.again(ctx, l)
}

// supersede leaves no run to start for a head that is gone: a terminal run takes the id, so
// a creator that inserts late finds it taken; one that was first is cancelled while queued.
func (s *Service) supersede(ctx context.Context, l *model.Lane) error {
	run, err := s.claimID(ctx, l, true)
	if err != nil || run.State != runmodel.RunQueued {
		return err
	}
	_, err = s.cancel(ctx, l, reasonLeft, bson.E{Key: "repair.left", Value: true})
	return err
}

// cancel ends the run if no runner holds it, and returns the run as it is after that.
func (s *Service) cancel(ctx context.Context, l *model.Lane, reason string, more ...bson.E) (*runmodel.Run, error) {
	set := append(bson.D{
		{Key: "state", Value: runmodel.RunFailed},
		{Key: "reason", Value: reason},
		{Key: "updatedAt", Value: s.now()},
	}, more...)
	if _, err := s.cfg.Runs.SetIfQueued(ctx, l.TenantID, l.RunID, set); err != nil {
		return nil, err
	}
	return s.cfg.Runs.Get(ctx, l.TenantID, l.RunID)
}
