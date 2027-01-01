package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/entitlements"
	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/tags"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// ActiveRunners lists the caller's runners that are not revoked.
type ActiveRunners interface {
	FindActive(ctx context.Context) ([]*model.Runner, error)
}

// RunAllowance counts a run against the day's allowance; giveBack returns it
// when no run came of it (entitlements.Service).
type RunAllowance interface {
	Reserve(ctx context.Context, q entitlements.Quota) (giveBack func(context.Context), err error)
}

// GoalBuilder writes the goal of a hosted session (SessionGoals).
type GoalBuilder interface {
	Build(ctx context.Context, t *taskmodel.Task) (string, error)
}

// ScheduledStart queues the run of a scheduled message that found no live
// session: hands-on in herdr, or a session the runner hosts where the
// computer has no herdr. It runs in the waiter. The lease in the hub checks the task
// again (claim, dependencies, repos) before a runner gets the run, and ends
// it with the reason when it may not start. All fields are required.
type ScheduledStart struct {
	Runs      runner.RunStorage
	Runners   ActiveRunners
	Workflows runner.Workflows
	Plan      RunAllowance
	Goals     GoalBuilder
	// Repos are the project's confirmed repos.
	Repos func(ctx context.Context, projectID bson.ObjectID) ([]string, error)
	Log   *zap.Logger
	Now   func() time.Time
}

// Started reports whether message id has a run, and on which machine. A run
// whose workflow may be missing (a crash right after it was stored) gets it.
func (s *ScheduledStart) Started(ctx context.Context, tenantID string, id bson.ObjectID) (machine string, ok bool, err error) {
	r, err := s.Runs.Get(ctx, tenantID, id)
	if errors.Is(err, runner.ErrRunNotFound) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if r.State == model.RunQueued {
		if err := s.Workflows.StartRun(ctx, r); err != nil {
			return "", false, err
		}
	}
	if r.Start == nil {
		return r.RunnerName, true, nil
	}
	return r.Start.On, true, nil
}

// Start queues the run on the one online runner of in.Machine and returns
// that runner's name. Called again for the same message, also at the same
// time, it returns the run that is there. Only a run that was queued uses up
// the day's allowance.
func (s *ScheduledStart) Start(ctx context.Context, t *taskmodel.Task, in *runner.ScheduledStartInput) (string, error) {
	if !tags.IsAgentTask(t) {
		return "", ErrNotForAgent
	}
	ctx = actor.WithOwner(ctx, in.Person) // their machines, not another member's
	active, err := s.Runners.FindActive(ctx)
	if err != nil {
		return "", fmt.Errorf("list runners: %w", err)
	}
	now := s.Now()
	rn, err := startRunner(active, in, now)
	if err != nil {
		return "", err
	}
	r := &model.Run{
		ID: in.ID, TenantID: tenant.MustGet(ctx), OwnerID: caller(ctx), TaskID: t.ID, TaskKey: t.Key, Title: t.Title, Mode: model.ModeHandsOn,
		PinnedRunnerID: &rn.ID, Start: &model.RunStart{Folder: in.Folder, Prompt: in.Prompt, On: rn.Name}, Scheduled: true,
		State: model.RunQueued, CreatedAt: now, UpdatedAt: now,
	}
	if err = s.outOfCheckout(ctx, t, rn, r); err != nil {
		return "", err
	}
	if !slices.Contains(rn.Status.Modes, model.ModeHandsOn) {
		r.Mode, r.Pipeline = model.ModeAuto, model.SessionPipeline
		text, gerr := s.Goals.Build(ctx, t)
		if gerr != nil {
			return "", gerr // a session without its rules must not start
		}
		r.Goal = &model.SessionGoal{Version: 1, Text: text, At: now}
	}
	giveBack, err := s.Plan.Reserve(ctx, entitlements.QuotaAgentRuns)
	if err != nil {
		return "", err
	}
	if cerr := s.Runs.Create(ctx, r); cerr != nil {
		return s.notCreated(ctx, r, giveBack, cerr)
	}
	if err := s.Workflows.StartRun(ctx, r); err != nil {
		// Without its workflow nobody watches the deadlines: end it now.
		logctx.L(ctx, s.Log).Error("start the workflow of a scheduled start", zap.String("run", r.ID.Hex()), zap.Error(err))
		if serr := endUnstarted(ctx, s.Runs, r, now, giveBack); serr != nil {
			return "", serr
		}
		return "", errx.Conflict(noWorkflowReason)
	}
	return rn.Name, nil
}

// notCreated handles a Create that failed with cause. The use is given back
// when this call stored no run: another delivery of the message did, another
// run of the task is live, or the insert failed. When that cannot be told
// it stays counted: the run may be there.
func (s *ScheduledStart) notCreated(ctx context.Context, r *model.Run, giveBack func(context.Context), cause error) (string, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	refused := errors.Is(cause, runner.ErrRunLive)
	if refused {
		giveBack(ctx)
	}
	machine, ok, err := s.Started(ctx, r.TenantID, r.ID)
	switch {
	case err != nil:
		return "", errors.Join(fmt.Errorf("look for the message's run: %w", err), fmt.Errorf("create it: %w", cause))
	case ok:
		return machine, nil
	case !refused:
		giveBack(ctx)
	}
	return "", cause
}

// startRunner picks the runner of the computer named in in.
func startRunner(active []*model.Runner, in *runner.ScheduledStartInput, now time.Time) (*model.Runner, error) {
	label := strings.ToLower(strings.TrimSpace(in.Machine))
	var found *model.Runner
	for _, rn := range active {
		if !rn.Online(now) || !slices.Contains(rn.Labels(), label) {
			continue
		}
		if found != nil {
			return nil, errx.Conflict("several computers are called " + in.Machine)
		}
		found = rn
	}
	switch {
	case found == nil:
		return nil, errx.Conflict("no runner is online on " + in.Machine)
	case !slices.Contains(found.Status.Modes, model.ModeHandsOn) && !slices.Contains(found.Status.Pipelines, model.SessionPipeline):
		return nil, errx.Conflict(found.Name + " has no herdr and does not host sessions. Install herdr there, or install Docker, set \"keeperSessions\": true in ~/.config/iamhero/runner.json and restart the runner")
	case !canStart(&found.Status):
		return nil, errx.Conflict("the runner on " + found.Name + " is too old: update it")
	case len(found.Seats) > 0 && !slices.Contains(found.Seats, in.Person):
		// The text runs on that computer with its owner's Claude login.
		return nil, errx.Conflict(found.Name + " is another member's computer")
	}
	return found, nil
}

// canStart: the runner can open a session in a given folder, in herdr when it
// has it, else as a session it hosts.
func canStart(st *model.Status) bool {
	if slices.Contains(st.Modes, model.ModeHandsOn) {
		return st.StartFolder
	}
	return st.StartHosted
}
