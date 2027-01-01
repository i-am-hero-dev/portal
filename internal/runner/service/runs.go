package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/tags"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// ErrNotForAgent: the task lacks the agent context (HERO-164).
var ErrNotForAgent = errx.Validation("this task is not for an agent: add the context agent first")

// Tasks is what runs need from the task domain.
type Tasks interface {
	GetByID(ctx context.Context, id string) (*taskmodel.Task, error)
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
	cfg           RunConfig
	app           AppGitHub           // optional: branch delivery by the App
	links         TaskLinks           // optional: PR links on the task
	prs           TaskPRs             // optional: PRs GitHub reported for the task
	tests         TestJobs            // optional: read tokens for test jobs
	resolutions   TestJobs            // optional: read tokens for merge patches
	tokens        RunTokens           // optional: task-scoped MCP tokens (HERO-165)
	templates     tags.TemplateLister // optional: template: tag check at queue (HERO-286)
	scheduled     ScheduledTasks      // optional: scheduled runs of repeating tasks (HERO-286)
	schedule      scheduleClock
	attacher      Attacher         // optional: result files of scratch runs (HERO-189)
	reviewer      Reviewer         // optional: check@v1 reviews
	reports       Reports          // optional: results of runs without commits
	verdicts      Verdicts         // optional: automatic reviews (check@v2)
	qaRounds      QARounds         // optional: results of QA runs (epic-qa@v1)
	notify        Notifier         // optional: live push to open task pages (HERO-160)
	runners       RunnerCheck      // optional: a lease re-checks its runner (HERO-156 review)
	endpoints     EndpointResolver // optional: auto runs (HERO-158)
	status        TaskStatus       // optional: hand-over to review (HERO-158)
	repoRoutes    tags.RouteLister // optional: repo: tags re-checked against the project (HERO-212)
	repoDefaults  RepoDefaults     // optional: the project's default repo (HERO-183)
	pipelines     PipelineDefaults // optional: the project's default pipeline
	danger        DangerPolicy     // optional: danger mode; nil refuses it
	plan          RunAllowance     // optional: daily run allowance (HERO-260)
	tiers         TierNotes        // optional: the tier line of the agent's prompt
	readFirst     ReadFirst        // optional: what the agent reads first
	goals         *SessionGoals    // optional: the goal of hosted sessions
	orchestrators OrchestratorGate // optional: orchestrator runs; nil refuses them
	commitReviews *CommitReviews   // optional: hosted reviews of a commit
	past          PastFinder       // optional: findings of earlier reviews
	rounds        RoundOf          // optional: the review round a checker is told
	reviewHolds   ReviewHolds      // optional: a review waits with its reviewer
	firstWork     FirstWork        // optional: which tasks were worked on
	timeFn        func() time.Time
	pollEvery     time.Duration   // how often Lease looks for a queued run while it waits
	stopping      <-chan struct{} // closed when the hub shuts down: waiting leases answer "nothing" at once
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

// SetStopping gives Lease a channel that is closed when the hub shuts down.
// A lease waits up to 25 seconds for a run; without this every connected
// runner would hold the shutdown's drain until its wait ran out, past the
// shutdown deadline. The runner takes the empty answer and asks again.
func (s *Runs) SetStopping(ch <-chan struct{}) { s.stopping = ch }

// startable refuses a task that is not for an agent, that someone else
// holds, or that is not a next action.
//
// A resume (r.ClaimFrom set) passes a claim that was taken while the
// resumed run lived: that is the session it continues. A claim from before
// or after it is someone else's and refuses it (HERO-159 review).
func (s *Runs) startable(ctx context.Context, t *taskmodel.Task, r *model.Run) error {
	if r.Orchestrator != nil {
		return s.mayOrchestrate(ctx, r.Orchestrator)
	}
	if r.Review != nil {
		// It reads a commit of handed-over work: whose claim the task has, or
		// whether it is a next action, does not matter. The repo does.
		return s.checkRepos(ctx, t, r.Repos)
	}
	if r.ReviewsEpic() {
		// A commit is read whatever became of its task.
		if r.CommitReview == nil && r.QA == nil && t.WorkStatus() != taskmodel.StatusReview {
			return errx.Conflict("the epic is not in review any more")
		}
		return s.checkRepos(ctx, t, r.Repos)
	}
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
	r, err := s.queueIf(ctx, taskID, mode, nil, with)
	if err == nil && mode != model.ModeTest {
		s.workBegan(ctx, r)
	}
	return r, err
}

// queueIf is queue for a caller that decides last, by the task as it is then, and that
// records the hand-out itself.
func (s *Runs) queueIf(ctx context.Context, taskID, mode string, may func(context.Context) error, with func(*model.Run)) (*model.Run, error) {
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
		ID: bson.NewObjectID(), TenantID: tenant.MustGet(ctx), OwnerID: caller(ctx), TaskID: t.ID, TaskKey: t.Key, Mode: mode, Repos: tags.Repos(t), Title: t.Title,
		State: model.RunQueued, CreatedAt: now, UpdatedAt: now,
	}
	if mode == model.ModeAuto {
		if r.Pipeline, err = s.pipelineFor(ctx, t, probe.Pipeline); err != nil {
			return nil, err
		}
	}
	with(r)
	r.ByAgent = actor.FromContext(ctx, r.TenantID).Type == actor.TypeAgent
	if err = s.agentMayStart(ctx, t.ProjectID, r); err != nil {
		return nil, err
	}
	if err = s.applyDanger(ctx, t.ProjectID, r); err != nil {
		return nil, err
	}
	if r.Pipeline == model.CodexPipeline {
		r.TaskData = taskText(t)
	}
	if r.Skills, err = tags.Skills(t); err != nil {
		return nil, err
	}
	if err = s.applyTemplate(ctx, t, r); err != nil {
		return nil, err
	}
	if err = s.applyDefaultRepo(ctx, t, r); err != nil {
		return nil, err
	}
	s.applyTierNote(ctx, t, r)
	if err = s.applyReadFirst(ctx, t, r); err != nil {
		return nil, err
	}
	if err = s.applyGoal(ctx, t, r); err != nil {
		return nil, err
	}
	giveBack, err := s.spendRun(ctx, r)
	if err != nil {
		return nil, err
	}
	if may != nil {
		if err = may(ctx); err != nil {
			giveBack(context.WithoutCancel(ctx))
			return nil, err
		}
	}
	if err = s.cfg.Runs.Create(ctx, r); err != nil {
		if notStored(ctx, s.cfg.Runs, r, err) {
			giveBack(context.WithoutCancel(ctx))
		}
		return nil, err
	}
	if err = s.cfg.Workflows.StartRun(ctx, r); err != nil {
		// Without its workflow nobody watches the deadlines: end it now.
		s.endUnwatched(ctx, r, giveBack)
		return nil, fmt.Errorf("start run workflow: %w", err)
	}
	if r.Danger || r.DangerChoice.Overrides {
		s.danger.DangerUsed(ctx, r)
	}
	s.approve(ctx, r)
	logctx.L(ctx, s.cfg.Log).Info("run queued", zap.String("run", r.ID.Hex()), zap.String("task", r.TaskKey))
	return r, nil
}
