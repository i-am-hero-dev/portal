package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.uber.org/zap"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/entitlements"
	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/turnlimit"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// TickStore gives the live session of an orchestrator its next turn. Both refuse
// with runner.ErrNotIdle when the session does not wait for one.
type TickStore interface {
	NextTick(ctx context.Context, tenantID string, runID bson.ObjectID, tick *model.Tick, text string) error
	FinishSession(ctx context.Context, tenantID string, runID bson.ObjectID, why string, now time.Time) error
}

// OrchestratorRuns queues the run of a project's orchestrator: a hosted Claude
// session without a repo. All fields but Limit are required.
type OrchestratorRuns struct {
	Runs      runner.RunStorage
	Hosts     Hosts
	Ticks     TickStore
	Workflows runner.Workflows
	Plan      RunAllowance
	// Limit ends a turn that hangs, beside the workflow of the run; nil = only that does.
	Limit *turnlimit.Limit
	Log   *zap.Logger
	Now   func() time.Time
}

// Ready refuses when the machine that would get the run is missing or offline, or
// its login is at the usage limit.
func (s *OrchestratorRuns) Ready(ctx context.Context, projectID bson.ObjectID) error {
	rn, err := s.Hosts.pick(ctx, projectID, hostsOrchestrators)
	if err != nil {
		return err
	}
	if !rn.Online(s.Now()) {
		return errx.Conflict("the runner on " + rn.Name + " is offline")
	}
	return s.Hosts.Logins.free(ctx, projectID, rn)
}

// StartOrchestrator queues the run for the person in ctx. The slot makes it the
// only live one: runner.ErrSlotTaken when another run has it.
func (s *OrchestratorRuns) StartOrchestrator(ctx context.Context, in *runner.OrchestratorStart) error {
	rn, err := s.Hosts.pick(ctx, in.ProjectID, hostsOrchestrators)
	if err != nil {
		return err
	}
	giveBack, err := s.Plan.Reserve(ctx, entitlements.QuotaAgentRuns)
	if err != nil {
		return err
	}
	now := s.Now()
	r := &model.Run{
		ID: in.ID, TenantID: tenant.MustGet(ctx), OwnerID: caller(ctx), TaskID: in.Goal.ID, TaskKey: in.Goal.Key, Title: "Orchestrator of " + in.ProjectKey,
		Mode: model.ModeAuto, Pipeline: model.SessionPipeline, Lane: model.OrchestratorLane, PinnedRunnerID: &rn.ID, Scheduled: true,
		Orchestration: model.Orchestration{Slot: in.Slot, Orchestrator: &model.OrchestratorJob{ProjectID: in.ProjectID, ProjectKey: in.ProjectKey, Rules: in.Rules, Prompt: in.Prompt, Tick: &model.Tick{ID: in.ID, At: now, Watched: true}}},
		State:         model.RunQueued, CreatedAt: now, UpdatedAt: now,
	}
	if err = s.Runs.Create(ctx, r); err != nil {
		if notStored(ctx, s.Runs, r, err) {
			giveBack(context.WithoutCancel(ctx))
			return err
		}
		// Only the answer was lost, maybe with ctx: the run needs its workflow.
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if _, gerr := s.Runs.Get(ctx, r.TenantID, r.ID); gerr != nil {
			return err
		}
	}
	if err = s.Workflows.StartRun(ctx, r); err != nil {
		if eerr := endUnstarted(ctx, s.Runs, r, now, giveBack); eerr != nil {
			logctx.L(ctx, s.Log).Error("end an orchestrator run without a workflow", zap.String("run", r.ID.Hex()), zap.Error(eerr))
		}
		return fmt.Errorf("start run workflow: %w", err)
	}
	logctx.L(ctx, s.Log).Info("orchestrator run queued", zap.String("run", r.ID.Hex()), zap.String("project", in.ProjectKey))
	return nil
}

// StartTick sends the session its next message.
func (s *OrchestratorRuns) StartTick(ctx context.Context, runID, tickID bson.ObjectID, text string) error {
	return s.Ticks.NextTick(ctx, tenant.MustGet(ctx), runID, &model.Tick{ID: tickID, At: s.Now(), Watched: true}, text)
}

// FinishSession ends a session that waits. why says why a new one takes over, "" when none does.
func (s *OrchestratorRuns) FinishSession(ctx context.Context, runID bson.ObjectID, why string) error {
	return s.Ticks.FinishSession(ctx, tenant.MustGet(ctx), runID, why, s.Now())
}

// endTimedOut makes the end of a run that iamhero stopped for its time a
// failure: its computer only knows that it was told to stop, and says "Stopped
// by owner". What else it says stays.
func endTimedOut(prev *model.Run, rep *runner.Report, set bson.D) bson.D {
	if !prev.FailedByTime() || rep.ExitCode != nil && *rep.ExitCode == 0 {
		return set
	}
	said := prev.State == model.RunExited // then its first report had the reason
	for i := range set {
		switch {
		case set[i].Key == "state" && rep.State == model.RunCleaned:
			set[i].Value = model.RunFailed
		case set[i].Key == "reason":
			set[i].Value = prev.WhyTimedOut() + strings.TrimPrefix(rep.Error, "Stopped by owner")
			said = true
		}
	}
	if !said && prev.Orchestrator.Silent && model.AgentDone(rep.State) {
		return append(set, bson.E{Key: reasonField, Value: prev.WhyTimedOut()})
	}
	return set
}

// Watch gives a live run its workflow when it has none, as after a crash
// between the two: nothing else would ever end it. A second call does nothing. It also
// ends a turn that hangs, whatever the workflow does: closed when the run is over by that.
func (s *OrchestratorRuns) Watch(ctx context.Context, id bson.ObjectID) (closed bool, err error) {
	r, err := s.Runs.Get(ctx, tenant.MustGet(ctx), id)
	if err != nil || !model.IsLive(r.State) {
		return false, err
	}
	closed, err = s.limitTurn(ctx, r)
	// Also after a close: the workflow tells everybody else that the run is over.
	return closed, errors.Join(err, s.Workflows.StartRun(ctx, r))
}

func (s *OrchestratorRuns) limitTurn(ctx context.Context, r *model.Run) (closed bool, err error) {
	if s.Limit == nil {
		return false, nil
	}
	did, err := s.Limit.Check(ctx, r)
	if err != nil {
		return false, err
	}
	if did.Why != "" {
		logctx.L(ctx, s.Log).Warn("orchestrator run hangs", zap.String("run", r.ID.Hex()), zap.String("reason", did.Why), zap.Bool("closed", did.Closed), zap.NamedError("claims", did.Claims))
	}
	return did.Closed, nil
}

// OrchestratorGate says whether the orchestrator of a project may still run: it
// may have been paused, or have spent its limit, while its run was queued.
type OrchestratorGate interface {
	MayRun(ctx context.Context, projectID bson.ObjectID) error
	ReviewBudget
}

// ReviewBudget says whether a hosted review of a project may start now: the
// owner can give the reviews a limit for the day.
type ReviewBudget interface {
	MayReview(ctx context.Context, projectID bson.ObjectID) error
}

// mayReview returns *reaction.NotNow at the limit: the budget is back tomorrow,
// so a review that iamhero started by itself waits for it.
func mayReview(ctx context.Context, b ReviewBudget, projectID bson.ObjectID) error {
	if b == nil {
		return nil
	}
	err := b.MayReview(ctx, projectID)
	var no *errx.Error
	if errors.As(err, &no) && no.Kind() == errx.KindConflict {
		return &reaction.NotNow{Why: err.Error(), Err: err}
	}
	return err
}

// SetOrchestratorGate lets this hub hand out orchestrator runs; without it
// they are refused. Call it after SetCommitReviews, which then ask it as well.
func (s *Runs) SetOrchestratorGate(g OrchestratorGate) {
	s.orchestrators = g
	if s.commitReviews != nil {
		s.commitReviews.Budget = g
	}
}

func (s *Runs) mayOrchestrate(ctx context.Context, job *model.OrchestratorJob) error {
	if s.orchestrators == nil {
		return errx.Conflict("this server runs no orchestrators")
	}
	return s.orchestrators.MayRun(ctx, job.ProjectID)
}
