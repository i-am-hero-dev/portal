package reaction

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// Names registered on the waiter's main task queue.
const (
	WorkflowName     = "reaction.review"
	beginActivity    = "reaction.begin"
	lookActivity     = "reaction.look"
	endActivity      = "reaction.end"
	giveUpActivity   = "reaction.give_up"
	finishActivity   = "reaction.finish"
	PlanWorkflowName = "reaction.plan"
	planActivity     = "reaction.plan_activity"
	// planFailedActivity says on the task that its hand-over got no review.
	planFailedActivity = "reaction.plan_failed"
	// epicActivity asks again for the review of an epic that had to wait.
	epicActivity = "reaction.epic"
	// planSignal carries a newer PlanInput to a plan that runs.
	planSignal = "plan-again"
	// VerdictSignal tells the workflow that the record was settled.
	VerdictSignal = "verdict"
)

// lookEvery is how often a review without a signal is looked at: a run that
// died sends none.
const lookEvery = time.Minute

// laterEvery is how often a review that may not start yet is tried again.
const laterEvery = 10 * time.Minute

// Input names one record.
type Input struct {
	TenantID string `json:"tenantID"`
	ID       string `json:"id"`
	// Seen is, for giving up, the run of the last reviewer that the workflow ended.
	Seen string `json:"seen,omitempty"`
	// Renewals is that of the record the workflow was launched for, see renewed.go.
	Renewals int `json:"renewals,omitempty"`
}

// WorkflowID of a record's review.
func WorkflowID(id bson.ObjectID) string { return "reaction-" + id.Hex() }

func retried(ctx workflow.Context) workflow.Context {
	return workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: time.Minute,
		RetryPolicy:         &temporal.RetryPolicy{InitialInterval: 5 * time.Second, BackoffCoefficient: 2, MaximumInterval: time.Minute, MaximumAttempts: 20},
	})
}

// Workflow follows one record to its end: up to MaxAttempts reviewers, each
// with AttemptTime, then the comment and what follows from the verdict.
func Workflow(ctx workflow.Context, in Input) error {
	ctx = retried(ctx)
	launched(ctx) // the first look answers what came before it
	state, reason, seen := StateFailed, "", ""
	for n := range MaxAttempts {
		step, err := begin(ctx, in, n)
		if temporal.IsCanceledError(err) || gone(err) {
			return err
		}
		if err != nil { // the reason is in the log; the task must not wait forever
			workflow.GetLogger(ctx).Error("start a reviewer", "attempt", n, "error", err)
			step = Step{Outcome: Dead, Why: "its run could not be started"}
		}
		if step.Outcome == Working {
			if step, err = watch(ctx, in, n); err != nil {
				return err
			}
		}
		if step.Outcome == Renewed {
			in.Renewals = step.Renewals
			return workflow.NewContinueAsNewError(ctx, WorkflowName, in)
		}
		switch step.Outcome {
		case Over:
			// Settled: nothing is left to stop. Replaced by a newer commit: its run is.
			if err = workflow.ExecuteActivity(ctx, endActivity, in, n, "a newer commit replaced this one").Get(ctx, nil); err != nil {
				return fmt.Errorf("stop attempt %d: %w", n, err)
			}
			return afterOver(ctx, WorkflowName, in)
		case Nobody:
			if n == 0 {
				reason = "every model that could review it worked on it"
			}
		case Unknown:
			reason = "it is not known which model did the work, so another one cannot be chosen"
		case Dead:
			state, reason = StateFailed, "the reviewers gave no verdict"
		case Working:
			state, reason = StateExpired, fmt.Sprintf("no verdict within %d minutes", int(AttemptTime.Minutes()))
			step.Why = reason
		}
		if step.Outcome == Nobody || step.Outcome == Unknown {
			break
		}
		var run string
		if err = workflow.ExecuteActivity(ctx, endActivity, in, n, step.Why).Get(ctx, &run); err != nil {
			return fmt.Errorf("end attempt %d: %w", n, err)
		}
		seen = cmp.Or(run, seen)
	}
	return giveUp(ctx, in, seen, state, reason)
}

// gone: the record was deleted, there is nothing to say anything about.
func gone(err error) bool {
	var app *temporal.ApplicationError
	return errors.As(err, &app) && app.NonRetryable()
}

// begin starts attempt n; it waits up to AuthorTime for the author's model, and
// for as long as it takes while no review may start.
func begin(ctx workflow.Context, in Input, n int) (Step, error) {
	deadline := workflow.Now(ctx).Add(AuthorTime)
	for {
		var s Step
		if err := workflow.ExecuteActivity(ctx, beginActivity, in, n).Get(ctx, &s); err != nil {
			return s, fmt.Errorf("begin attempt %d: %w", n, err)
		}
		wait := lookEvery
		switch {
		case s.Outcome == Later: // a newer commit or a verdict ends this too
			wait = laterEvery
		case s.Outcome != Unknown || !workflow.Now(ctx).Before(deadline):
			return s, nil
		}
		if err := workflow.Sleep(ctx, wait); err != nil {
			return s, err
		}
	}
}

// watch waits for the end of attempt n. Working = it ran out of time.
func watch(ctx workflow.Context, in Input, n int) (Step, error) {
	deadline := workflow.Now(ctx).Add(AttemptTime)
	verdict := workflow.GetSignalChannel(ctx, VerdictSignal)
	every := lookEvery
	for {
		tctx, cancel := workflow.WithCancel(ctx)
		sel := workflow.NewSelector(ctx)
		sel.AddReceive(verdict, func(c workflow.ReceiveChannel, _ bool) { c.Receive(ctx, nil) })
		sel.AddFuture(workflow.NewTimer(tctx, every), func(workflow.Future) {})
		sel.Select(ctx)
		cancel()
		var s Step
		if err := workflow.ExecuteActivity(ctx, lookActivity, in, n).Get(ctx, &s); err != nil {
			return s, fmt.Errorf("look at attempt %d: %w", n, err)
		}
		if s.Outcome == Paused {
			deadline = workflow.Now(ctx).Add(AttemptTime)
			every = laterEvery // it can take days: a look each minute would fill the history
			continue
		}
		if every != lookEvery { // it works again, and has its whole time
			every = lookEvery
			if workflow.GetVersion(ctx, "time-after-a-pause", workflow.DefaultVersion, 1) == 1 {
				deadline = workflow.Now(ctx).Add(AttemptTime)
			}
		}
		if s.Outcome != Working || !workflow.Now(ctx).Before(deadline) {
			return s, nil
		}
	}
}

func finish(ctx workflow.Context, in Input) error {
	if err := workflow.ExecuteActivity(ctx, finishActivity, in).Get(ctx, nil); err != nil {
		return fmt.Errorf("finish the review: %w", err)
	}
	return nil
}

// Worker is what the waiter registers. Launch starts Workflow for a record; one
// that runs already stays.
type Worker struct {
	Planner  *Planner
	Reviewer *Reviewer
	Codex    *Codex
	Effects  *Effects
	Launch   func(ctx context.Context, r *Record) error
	Epics    Epics // optional: reviews of whole epics
	Pushed   *Pushed
	Trains   Trains // optional: the tests of a commit before its reviews

	sinceAsked func(context.Context) time.Duration // nil: by the clock of Temporal
}

// Epics starts the review of an epic that was moved to review. It is called for
// every task and does nothing for one without subtasks; a repeat changes nothing.
type Epics interface {
	// *NotNow = it may start later, ask again.
	Start(ctx context.Context, t *taskmodel.Task, person string) error
}

// Register registers the workflows and their activities.
func (k *Worker) Register(w worker.Registry) {
	w.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	w.RegisterWorkflowWithOptions(PlanWorkflow, workflow.RegisterOptions{Name: PlanWorkflowName})
	reg := func(name string, f any) { w.RegisterActivityWithOptions(f, activity.RegisterOptions{Name: name}) }
	reg(beginActivity, func(ctx context.Context, in Input, n int) (s Step, err error) {
		err = withRecord(ctx, in, func(ctx context.Context, id bson.ObjectID) error { s, err = k.Reviewer.Begin(ctx, id, n); return err })
		return asStep(s, err)
	})
	reg(lookActivity, func(ctx context.Context, in Input, n int) (s Step, err error) {
		err = withRecord(ctx, in, func(ctx context.Context, id bson.ObjectID) error { s, err = k.Reviewer.Look(ctx, id, n); return err })
		return asStep(s, err)
	})
	k.registerEnds(reg)
	reg(finishActivity, func(ctx context.Context, in Input) error { return withRecord(ctx, in, k.Effects.Finish) })
	reg(planActivity, k.plan)
	reg(epicActivity, k.epic)
	w.RegisterWorkflowWithOptions(PushedWorkflow, workflow.RegisterOptions{Name: PushedWorkflowName})
	reg(pushedActivity, k.pushed)
	reg(pushedFailedActivity, k.pushedFailed)
	k.Codex.register(w)
	reg(planFailedActivity, k.planFailed)
}

func withRecord(ctx context.Context, in Input, do func(context.Context, bson.ObjectID) error) error {
	id, err := bson.ObjectIDFromHex(in.ID)
	if err != nil || in.TenantID == "" {
		return temporal.NewNonRetryableApplicationError("bad review input", "BadInput", err)
	}
	err = do(ForRenewal(asReviewer(ctx, in.TenantID), in.Renewals), id)
	if errors.Is(err, ErrNotFound) {
		return temporal.NewNonRetryableApplicationError("the review record is gone", "Gone", err)
	}
	return err
}

func asReviewer(ctx context.Context, tenantID string) context.Context {
	return actor.Set(tenant.Set(ctx, tenantID), actor.Actor{ID: "reviewer", Type: actor.TypeSystem, Name: "reviewer"})
}
