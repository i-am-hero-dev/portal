package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/entitlements"
	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/tags"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// ErrNotForAgent: the task lacks the agent context (HERO-164).
var ErrNotForAgent = errx.Validation("this task is not for an agent: add the context agent first")

// Tasks is what runs need from the task domain.
type Tasks interface {
	GetByID(ctx context.Context, id string) (*taskmodel.Task, error)
}

// Availability says whether a task is a next action now (gtd engine: not
// deferred, no open dependencies, no paused context). The hub implements
// it with the gtd snapshot.
type Availability interface {
	Available(ctx context.Context, t *taskmodel.Task) (bool, error)
}

// RunConfig holds the run service dependencies; all are required.
type RunConfig struct {
	Runs      runner.RunStorage
	Tasks     Tasks
	Available Availability
	Workflows runner.Workflows
	Log       *zap.Logger
}

// Runs implements runner.RunService.
type Runs struct {
	cfg          RunConfig
	app          AppGitHub           // optional: branch delivery by the App
	links        TaskLinks           // optional: PR links on the task
	prs          TaskPRs             // optional: PRs GitHub reported for the task
	tokens       RunTokens           // optional: task-scoped MCP tokens (HERO-165)
	templates    tags.TemplateLister // optional: template: tag check at queue (HERO-286)
	scheduled    ScheduledTasks      // optional: scheduled runs of repeating tasks (HERO-286)
	schedule     scheduleClock
	attacher     Attacher             // optional: result files of scratch runs (HERO-189)
	notify       Notifier             // optional: live push to open task pages (HERO-160)
	runners      RunnerCheck          // optional: a lease re-checks its runner (HERO-156 review)
	endpoints    EndpointResolver     // optional: auto runs (HERO-158)
	status       TaskStatus           // optional: hand-over to review (HERO-158)
	repoRoutes   tags.RouteLister     // optional: repo: tags re-checked against the project (HERO-212)
	repoDefaults RepoDefaults         // optional: the project's default repo (HERO-183)
	plan         entitlements.Checker // optional: daily run allowance (HERO-260)
	timeFn       func() time.Time
	pollEvery    time.Duration // how often Lease looks for a queued run while it waits
}

var _ runner.RunService = (*Runs)(nil)

// NewRuns creates the run service.
func NewRuns(cfg RunConfig) (*Runs, error) {
	if cfg.Runs == nil || cfg.Tasks == nil || cfg.Available == nil || cfg.Workflows == nil || cfg.Log == nil {
		return nil, errors.New("run service: runs, tasks, availability, workflows and logger are required")
	}
	return &Runs{cfg: cfg, timeFn: utc.DefaultTimeFn(), pollEvery: time.Second}, nil
}

// SetPollEvery shortens the lease poll (tests).
func (s *Runs) SetPollEvery(d time.Duration) { s.pollEvery = d }

// startable refuses a task that is not for an agent, that someone else
// holds, or that is not a next action.
//
// A resume (r.ClaimFrom set) passes a claim that was taken while the
// resumed run lived: that is the session it continues. A claim from before
// or after it is someone else's and refuses it (HERO-159 review).
func (s *Runs) startable(ctx context.Context, t *taskmodel.Task, r *model.Run) error {
	if !tags.IsAgentTask(t) {
		return ErrNotForAgent
	}
	if t.Claim.ActiveAt(s.timeFn()) && !ownClaim(t.Claim, r) {
		return errx.Conflict(runner.ErrTaskClaimed.Error() + " (" + t.Claim.ActorName + ")")
	}
	if err := s.checkRepos(ctx, t, tags.Repos(t)); err != nil {
		return err
	}
	// A queued run that got the project's default repo re-checks it at lease
	// time too: the repo may have left the project meanwhile (HERO-183).
	if r.RepoFromDefault && len(r.Repos) > 0 {
		if err := s.checkDefaultRepo(ctx, t, r.Repos[0]); err != nil {
			return err
		}
	}
	ok, err := s.cfg.Available.Available(ctx, t)
	if err != nil {
		return fmt.Errorf("task availability: %w", err)
	}
	if !ok {
		return errx.Conflict("this task is not a next action now (deferred, waiting on another task, or its context is paused)")
	}
	return nil
}

// StartTest queues a dummy run and starts its workflow.
func (s *Runs) StartTest(ctx context.Context, taskID string) (*model.Run, error) {
	return s.start(ctx, taskID, model.ModeTest)
}

// StartAuto queues an agent run in a sandbox (HERO-158).
func (s *Runs) StartAuto(ctx context.Context, taskID string) (*model.Run, error) {
	return s.start(ctx, taskID, model.ModeAuto)
}

// StartHandsOn queues an interactive run in herdr (HERO-159).
func (s *Runs) StartHandsOn(ctx context.Context, taskID string) (*model.Run, error) {
	return s.start(ctx, taskID, model.ModeHandsOn)
}

func (s *Runs) start(ctx context.Context, taskID, mode string) (*model.Run, error) {
	return s.queue(ctx, taskID, mode, func(*model.Run) {})
}

// queue checks the task, creates the run (shaped by with) and starts its
// workflow.
func (s *Runs) queue(ctx context.Context, taskID, mode string, with func(*model.Run)) (*model.Run, error) {
	t, err := s.cfg.Tasks.GetByID(ctx, taskID)
	if err != nil {
		return nil, err
	}
	probe := &model.Run{}
	with(probe)
	if err = s.startable(ctx, t, probe); err != nil {
		return nil, err
	}
	now := s.timeFn()
	r := &model.Run{
		TenantID: tenant.MustGet(ctx), TaskID: t.ID, TaskKey: t.Key, Mode: mode, Repos: tags.Repos(t), Title: t.Title,
		State: model.RunQueued, CreatedAt: now, UpdatedAt: now,
	}
	with(r)
	if r.Skills, err = tags.Skills(t); err != nil {
		return nil, err
	}
	if err := s.applyTemplate(ctx, t, r); err != nil {
		return nil, err
	}
	if err := s.applyDefaultRepo(ctx, t, r); err != nil {
		return nil, err
	}
	if err := s.spendRun(ctx, mode); err != nil {
		return nil, err
	}
	if err := s.cfg.Runs.Create(ctx, r); err != nil {
		return nil, err
	}
	if err := s.cfg.Workflows.StartRun(ctx, r); err != nil {
		// Without its workflow nobody watches the deadlines: end it now.
		s.end(ctx, r, model.RunFailed, "could not start the run workflow")
		return nil, fmt.Errorf("start run workflow: %w", err)
	}
	s.approve(ctx, r)
	s.cfg.Log.Info("run queued", zap.String("run", r.ID.Hex()), zap.String("task", r.TaskKey))
	return r, nil
}

// Lease hands the runner the oldest queued run of its tenant, waiting up
// to wait for one (long poll). The claim rule is checked again here: the
// task may have been claimed since the run was queued, and then the run
// fails with the reason instead of running next to that session.
func (s *Runs) Lease(ctx context.Context, rn *model.Runner, wait time.Duration) (*model.Run, error) {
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
		case <-time.After(s.pollEvery):
		}
	}
}

func (s *Runs) leaseOnce(ctx context.Context, rn *model.Runner) (*model.Run, error) {
	for {
		q, err := s.cfg.Runs.OldestQueued(ctx, rn.TenantID, rn.ID, rn.Status.Modes)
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
