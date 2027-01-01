package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/entitlements"
	qamodel "iamhero.dev/internal/epicqa/model"
	qa "iamhero.dev/internal/epicqa/service"
	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/actor"
)

var _ qa.Walks = (*QAWalks)(nil)

// QAWalks runs the QA rounds of epics on the machines of a person. It runs in the
// waiter. All fields but Budget are required.
type QAWalks struct {
	Budget   ReviewBudget // nil: no limit
	Runs     runner.RunStorage
	Machines interface {
		FindActive(ctx context.Context) ([]*model.Runner, error)
	}
	Workflows runner.Workflows
	Plan      RunAllowance
	Now       func() time.Time
}

// noWalker is why no round can be walked today.
const noWalker = "no computer of yours with the iamhero runner can walk an app for QA"

// Ready implements epicqa/service.Walks. At the review budget of the project it returns
// reaction.NotNow: the caller asks again later.
func (s *QAWalks) Ready(ctx context.Context, projectID bson.ObjectID) (string, error) {
	m, err := seenLast(ctx, s.Machines, model.QAPipeline, model.QAPipeline)
	if err != nil {
		return "", err
	}
	if m == nil {
		return noWalker, nil
	}
	return "", mayReview(ctx, s.Budget, projectID)
}

// Queued implements epicqa/service.Walks.
func (s *QAWalks) Queued(ctx context.Context, r *qamodel.Round) (bool, error) {
	_, err := s.Runs.Get(ctx, r.TenantID, r.RunID)
	if errors.Is(err, runner.ErrRunNotFound) {
		return false, nil
	}
	return err == nil, err
}

// Walk implements epicqa/service.Walks. A run counts against the day's allowance of the
// person whose machine does it, and against the review budget of the project. When
// either is used up it returns reaction.NotNow and never says that the run is over: a
// start at the same moment may be queueing it.
func (s *QAWalks) Walk(ctx context.Context, r *qamodel.Round) (string, error) {
	have, err := s.Runs.Get(ctx, r.TenantID, r.RunID)
	switch {
	case err == nil && have.State == model.RunQueued: // a crash may have left it without its workflow
		return "", s.Workflows.StartRun(ctx, have)
	case err == nil && model.IsLive(have.State):
		return "", nil
	case err == nil && have.Reason != "":
		return "its run ended without a result: " + have.Reason, nil
	case err == nil:
		return "its run ended without a result", nil
	case !errors.Is(err, runner.ErrRunNotFound):
		return "", err
	}
	ctx = actor.WithOwner(ctx, r.OwnerID)
	machine, err := seenLast(ctx, s.Machines, model.QAPipeline, model.QAPipeline)
	if err != nil {
		return "", err
	}
	if machine == nil {
		return noWalker, nil
	}
	if err = mayReview(ctx, s.Budget, r.ProjectID); err != nil {
		return "", err
	}
	giveBack, err := s.Plan.Reserve(ctx, entitlements.QuotaAgentRuns)
	if err != nil {
		return "", s.unlessQueued(ctx, r, err)
	}
	run := s.run(ctx, r, machine)
	if err = s.Runs.Create(ctx, run); err != nil {
		giveBack(context.WithoutCancel(ctx))
		return "", s.unlessQueued(ctx, r, err)
	}
	return "", s.Workflows.StartRun(ctx, run)
}

// unlessQueued is nil when another start has queued the run meanwhile. Otherwise it is
// err, as reaction.NotNow for a refusal: no run is left today, or the run of the round
// before is still ending.
func (s *QAWalks) unlessQueued(ctx context.Context, r *qamodel.Round, err error) error {
	if there, gerr := s.Queued(ctx, r); gerr == nil && there {
		return nil
	}
	if isRefusal(err) {
		return &reaction.NotNow{Why: err.Error(), Err: err}
	}
	return fmt.Errorf("queue the QA run: %w", err)
}

func (s *QAWalks) run(ctx context.Context, r *qamodel.Round, machine *model.Runner) *model.Run {
	job := &model.QAJob{ProjectID: r.ProjectID, Repo: r.Repo, SHA: r.SHA, Model: r.Walker}
	for _, role := range r.Roles {
		job.Roles = append(job.Roles, model.QARole(role))
	}
	now := s.Now()
	return &model.Run{
		ID: r.RunID, TenantID: r.TenantID, OwnerID: caller(ctx), TaskID: r.EpicID, TaskKey: r.EpicKey, Title: fmt.Sprintf("QA round %d of %s", r.Number, r.EpicKey),
		TaskData: r.Brief(), Mode: model.ModeAuto, Pipeline: model.QAPipeline, Lane: model.QALane, Repos: []string{r.Repo}, QA: job, ReviewOf: r.ProjectID,
		PinnedRunnerID: &machine.ID, Scheduled: true, State: model.RunQueued, CreatedAt: now, UpdatedAt: now,
	}
}

// QARounds takes the result of a QA run (epicqa/service.Results).
type QARounds interface {
	Finish(ctx context.Context, runID bson.ObjectID, res *qamodel.Result) error
}

// SetQARounds enables QA rounds.
func (s *Runs) SetQARounds(r QARounds) { s.qaRounds = r }

// QAResult takes what the walker of the runner's own live run found.
func (s *Runs) QAResult(ctx context.Context, rn *model.Runner, runID string, res *qamodel.Result) error {
	id, err := bson.ObjectIDFromHex(runID)
	if err != nil || s.qaRounds == nil {
		return runner.ErrRunNotFound
	}
	r, err := s.cfg.Runs.Get(ctx, rn.TenantID, id)
	if err != nil {
		return err
	}
	if err = runner.CheckLease(ctx, r); err != nil {
		return err
	}
	if r.QA == nil || r.RunnerID == nil || *r.RunnerID != rn.ID || !model.IsLive(r.State) {
		return runner.ErrRunNotFound
	}
	ctx, cancel, err := admitEffect(ctx, s.cfg.Runs, r)
	if err != nil {
		return err
	}
	defer cancel()
	return s.qaRounds.Finish(ctx, r.ID, res)
}
