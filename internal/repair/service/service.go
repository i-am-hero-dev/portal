// Package service admits conflict-repair runs, lets them start against a session's claim,
// times them out, hands their task back to a session and recovers after a crash. Who owns
// a pull request's repair is its lane, one document whose phase moves only by conditional
// writes, so a webhook, a tick, a retry and the sweep may all run each step at once and
// exactly one moves it.
package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/repair"
	"iamhero.dev/internal/repair/model"
	runmodel "iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// handoffLease is how long one caller owns a hand-over before another may try it again.
const handoffLease = time.Minute

// admitTries is how often a look starts over when other runs come and go under it.
const admitTries = 3

var errAgain = errors.New("the lane changed: look again")

// Config holds what the service needs. Build makes the run (mode, prompt) and Watch starts
// the workflow that watches it; both and PRs come from auto-merge and the runner, so this
// package knows no prompt and no GitHub. Watch must be safe to call twice.
type Config struct {
	Lanes  repair.Lanes
	Tasks  repair.Tasks
	Runs   repair.Runs
	Budget repair.Budget
	Own    repair.Own
	PRs    repair.PullRequests
	Build  func(ctx context.Context, l *model.Lane) (*runmodel.Run, error)
	Watch  func(ctx context.Context, tenantID string, runID bson.ObjectID) error
	// Over is told of a run this package ended (runner service Over: revoke its token,
	// signal its end). Optional: nil in tests that do not look at it.
	Over   func(ctx context.Context, r *runmodel.Run)
	Logger *zap.Logger
}

// Validate reports a missing dependency.
func (c *Config) Validate() error {
	if c.Lanes == nil || c.Tasks == nil || c.Runs == nil || c.Budget == nil || c.Own == nil || c.PRs == nil ||
		c.Build == nil || c.Watch == nil || c.Logger == nil {
		return errors.New("repair service: every dependency is required")
	}
	return nil
}

// Service implements the reservation of conflict-repair runs.
type Service struct {
	cfg Config
	now func() time.Time
}

// New creates the service.
func New(cfg Config) (*Service, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &Service{cfg: cfg, now: utc.Now}, nil
}

// SetTimeFn sets the clock: tests put the timeout and the UTC day where they need them.
func (s *Service) SetTimeFn(fn func() time.Time) { s.now = fn }

// Ask names the conflict to repair: the pull request, its head and its task.
type Ask struct {
	TenantID  string
	Repo      string
	PR        int
	Head      string
	TaskID    bson.ObjectID
	TaskKey   string
	ProjectID bson.ObjectID
}

func (a Ask) pr() repair.PR {
	return repair.PR{TenantID: a.TenantID, Repo: a.Repo, Number: a.PR, Head: a.Head, TaskID: a.TaskID}
}

// Admit wins the lane of the pull request for one run that repairs it at head, and
// brings it as far as it can go. nil: the run owns the lane (the same run for every look at
// the same head and task). For the other answers see the errors of package repair.
func (s *Service) Admit(ctx context.Context, a Ask) (bson.ObjectID, error) {
	ctx = tenant.Set(ctx, a.TenantID) // the task reads are scoped by the tenant of ctx
	for range admitTries {
		if id, err := s.admit(ctx, a); !errors.Is(err, errAgain) {
			return id, err
		}
	}
	return bson.ObjectID{}, repair.ErrBusy
}

// admit is one try of Admit; errAgain: what it read was over before its write.
func (s *Service) admit(ctx context.Context, a Ask) (bson.ObjectID, error) {
	if id, done, err := s.existing(ctx, a); done {
		return id, err
	}
	if id, early, err := s.taskFree(ctx, a); early {
		return id, err
	}
	// A late look (a retry whose first answer was lost after its run ended) is judged
	// against the head of now: an old head gets no new run. A push after this read is
	// found by the owner of the reservation (make).
	cur, err := s.cfg.PRs.Current(ctx, a.pr())
	if err != nil {
		return bson.ObjectID{}, err
	}
	if cur.Head != a.Head {
		return bson.ObjectID{}, repair.ErrEnded
	}
	if err := s.cfg.Budget.MayRun(ctx, a.ProjectID); err != nil {
		return s.lost(ctx, a, fmt.Errorf("%w: %w", repair.ErrRefused, err), s.cfg.Lanes.Refuse)
	}
	l := s.newLane(a)
	won, err := s.cfg.Lanes.Reserve(ctx, l)
	if err != nil {
		return bson.ObjectID{}, err // unsure: the sweep settles a lane that was won
	}
	if !won {
		return s.lost(ctx, a, repair.ErrQuota, s.cfg.Lanes.RefuseUsedUp)
	}
	return l.RunID, ownedOr(s.settle(ctx, l))
}

// lost: this look gets no run of its own. A run that another look won meanwhile answers
// it (the same head and task: that run; else wait). Otherwise the refusal wins the lane
// itself and hands over like a run that is over, so no look is admitted at the same time. refuse is that write: it does not win a lane that
// is owned, nor, for the quota, one that has a run left today; then this look starts over.
func (s *Service) lost(ctx context.Context, a Ask, why error, refuse func(context.Context, *model.Lane) (bool, error)) (bson.ObjectID, error) {
	if id, done, err := s.existing(ctx, a); done {
		return id, err
	}
	if id, done, err := s.busy(ctx, a); done {
		return id, err
	}
	l := s.newLane(a)
	l.Phase, l.Why = model.Ending, why.Error()
	won, err := refuse(ctx, l)
	if err != nil {
		return bson.ObjectID{}, err // unsure: the sweep hands over a lane that was won
	}
	if !won {
		if id, done, err := s.existing(ctx, a); done {
			return id, err
		}
		return bson.ObjectID{}, errAgain // a run came and went, or one is left today
	}
	if err = s.handOver(ctx, l); errors.Is(err, repair.ErrBusy) {
		return bson.ObjectID{}, err // a run holds the task; the sweep hands over after it
	}
	if err != nil {
		return bson.ObjectID{}, fmt.Errorf("hand over after %v: %w", why, err)
	}
	return bson.ObjectID{}, why
}

func (s *Service) newLane(a Ask) *model.Lane {
	now := s.now()
	return &model.Lane{
		TenantID: a.TenantID, Repo: a.Repo, PR: a.PR, Day: model.DayOf(now), RunID: bson.NewObjectID(), TaskID: a.TaskID,
		TaskKey: a.TaskKey, ProjectID: a.ProjectID, Head: a.Head, Phase: model.Reserved, At: now, Deadline: now.Add(model.Timeout),
	}
}

// existing answers a look at a pull request whose lane a run owns: the same head and task
// get that run, anything else waits for it.
func (s *Service) existing(ctx context.Context, a Ask) (bson.ObjectID, bool, error) {
	l, err := s.cfg.Lanes.Get(ctx, a.TenantID, a.Repo, a.PR)
	switch {
	case errors.Is(err, repair.ErrNotFound):
		return bson.ObjectID{}, false, nil
	case err != nil:
		return bson.ObjectID{}, true, err
	case !l.Owned():
		return bson.ObjectID{}, false, nil
	case l.Head == a.Head && l.TaskID == a.TaskID:
		return l.RunID, true, ownedOr(s.settle(ctx, l))
	}
	return bson.ObjectID{}, true, repair.ErrBusy
}

// ownedOr turns the result of settle into Admit's answer: nil while the run owns the lane.
func ownedOr(owned bool, err error) error {
	if err != nil || owned {
		return err
	}
	return repair.ErrEnded
}

// taskFree is an early answer from reads: a run owns the task (its run, or wait), or a
// session or a hold has it (no run, and nothing to hand over). Only an answer: the grant
// on the task decides when a claim and a run meet.
func (s *Service) taskFree(ctx context.Context, a Ask) (bson.ObjectID, bool, error) {
	if id, done, err := s.busy(ctx, a); done {
		return id, true, err
	}
	t, err := s.cfg.Tasks.FindByID(ctx, a.TaskID)
	if err != nil {
		return bson.ObjectID{}, true, err
	}
	if t.Status != taskmodel.StatusReview || t.HeldBy != nil || t.Claim.ActiveAt(s.now()) {
		return bson.ObjectID{}, true, repair.ErrTaken
	}
	return bson.ObjectID{}, false, nil
}

// busy answers a look at a task that a run owns: with that run when another look won it
// for this head since the lane was read, else wait.
func (s *Service) busy(ctx context.Context, a Ask) (bson.ObjectID, bool, error) {
	owned, err := s.cfg.Lanes.OwnedForTask(ctx, a.TenantID, a.TaskID)
	if err != nil || !owned {
		return bson.ObjectID{}, err != nil, err
	}
	if id, done, err := s.existing(ctx, a); done {
		return id, true, err
	}
	return bson.ObjectID{}, true, repair.ErrBusy
}
