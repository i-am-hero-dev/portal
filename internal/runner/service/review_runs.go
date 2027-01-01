package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/entitlements"
	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

var _ reaction.Runs = (*ReviewRuns)(nil)

// ReviewRuns queues, watches and stops the runs of automatic reviews. It runs
// in the waiter; the lease in the hub checks the repo again. All fields but Budget and Rounds are required.
type ReviewRuns struct {
	Budget ReviewBudget // nil: the reviews have no limit
	// Rounds is the limit of backs, the one of the hosted reviews; nil: none.
	Rounds    func(ctx context.Context, taskID bson.ObjectID) error
	Runs      runner.RunStorage
	Workflows runner.Workflows
	Plan      RunAllowance
	Log       *zap.Logger
	Now       func() time.Time
}

// Start queues the attempt's run. One that is there stays, and gets its
// workflow when a crash left it without. A run counts against the day's
// allowance of the person whose machine does it.
func (s *ReviewRuns) Start(ctx context.Context, rec *reaction.Record, a *reaction.Attempt) error {
	have, err := s.Runs.Get(ctx, rec.TenantID, a.RunID)
	if err == nil {
		if have.State == model.RunQueued {
			return s.Workflows.StartRun(ctx, have)
		}
		return nil
	}
	if !errors.Is(err, runner.ErrRunNotFound) {
		return err
	}
	ctx = actor.WithOwner(ctx, rec.OwnerID)
	if err = mayReview(ctx, s.Budget, rec.ProjectID); err != nil {
		return err
	}
	if s.Rounds != nil {
		if err = s.Rounds(ctx, rec.TaskID); err != nil {
			return err
		}
	}
	giveBack, err := s.Plan.Reserve(ctx, entitlements.QuotaAgentRuns)
	if err != nil {
		if isRefusal(err) {
			return &reaction.Refusal{Why: err.Error()}
		}
		return err
	}
	now := s.Now()
	r := &model.Run{
		ID: a.RunID, TenantID: rec.TenantID, OwnerID: caller(ctx), TaskID: rec.TaskID, TaskKey: rec.TaskKey, Title: rec.Review + " review of " + rec.ShortSHA(),
		Mode: model.ModeAuto, Pipeline: model.ReviewPipeline, Lane: model.ReviewLane(rec.Review, rec.SHA), Repos: []string{rec.Repo}, Scheduled: true,
		Review:   &model.ReviewJob{Reaction: rec.ID, Repo: rec.Repo, SHA: rec.SHA, Commits: rec.Commits, Kind: rec.Review, Model: a.Model},
		ReviewOf: rec.ProjectID,
		State:    model.RunQueued, CreatedAt: now, UpdatedAt: now,
	}
	if err = s.Runs.Create(ctx, r); err != nil {
		giveBack(context.WithoutCancel(ctx))
		if errors.Is(err, runner.ErrRunLive) {
			// The attempt before it is still being stopped, or this start is a
			// repeat. Both are over soon; the caller tries again.
			return fmt.Errorf("another review of the task is running: %w", err)
		}
		return err
	}
	return s.Workflows.StartRun(ctx, r)
}

// Ended says why the run gave no verdict, "" while it works, reaction.ErrPaused
// while it waits for the reset of a usage limit, also one that is still queued.
func (s *ReviewRuns) Ended(ctx context.Context, tenantID string, runID bson.ObjectID) (string, error) {
	r, err := s.Runs.Get(ctx, tenantID, runID)
	if errors.Is(err, runner.ErrRunNotFound) {
		return "its run is gone", nil
	}
	if err != nil {
		return "", err
	}
	switch {
	case r.WaitsForLimit(), r.HeldAtLimit(s.Now()):
		return "", reaction.ErrPaused
	case model.IsLive(r.State):
		return "", nil
	case r.Reason != "":
		return r.Reason, nil
	}
	return "the run ended without a verdict", nil
}

// Stop ends a queued run and asks the runner of a running one to stop it. A
// run that is over, or was never made, needs nothing.
func (s *ReviewRuns) Stop(ctx context.Context, tenantID string, runID bson.ObjectID, reason string) error {
	set := endWith(model.RunCancelled, reason, s.Now())
	queued, err := s.Runs.SetIfQueued(ctx, tenantID, runID, set)
	if err != nil {
		return err
	}
	if !queued {
		_, err = s.Runs.SetIfLive(ctx, tenantID, runID, bson.D{{Key: "cancelRequested", Value: true}, {Key: "updatedAt", Value: s.Now()}})
		return err
	}
	r := &model.Run{ID: runID, TenantID: tenantID, State: model.RunCancelled}
	if err = s.Workflows.Signal(ctx, r); err != nil { // it looks by itself soon
		logctx.L(ctx, s.Log).Warn("signal a stopped review run", zap.String("run", runID.Hex()), zap.Error(err))
	}
	return nil
}

// endWith is the change that ends a run.
func endWith(state, reason string, at time.Time) bson.D {
	return bson.D{{Key: "state", Value: state}, {Key: reasonField, Value: reason}, {Key: "updatedAt", Value: at}}
}

// Verdicts stores what a review run found (reaction.Verdicts).
type Verdicts interface {
	Settle(ctx context.Context, reactionID, runID bson.ObjectID, rv *taskmodel.Review, round int) error
}

// SetVerdicts enables automatic reviews.
func (s *Runs) SetVerdicts(v Verdicts) { s.verdicts = v }

// errNoVerdicts: the hub was built without automatic reviews.
var errNoVerdicts = errx.Forbidden("automatic reviews are not enabled on this hub")

// taskText is the task as a run without iamhero tools reads it.
func taskText(t *taskmodel.Task) string {
	var b strings.Builder
	b.WriteString(t.Description + "\nDone criteria")
	for i := range t.Scenarios {
		b.WriteString("\n" + t.Scenarios[i].ID + " " + t.Scenarios[i].Text)
	}
	return b.String()
}
