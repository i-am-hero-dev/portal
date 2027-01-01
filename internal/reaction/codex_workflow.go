package reaction

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
)

// Names of the codex review on the waiter's main task queue.
const (
	CodexWorkflowName   = "reaction.codex_review"
	codexLookActivity   = "reaction.codex_look"
	codexExpireActivity = "reaction.codex_expire"
)

// CodexWorkflow follows one codex review to its end: a session is asked as soon
// as one is open, and after CodexTime without a verdict the person is told. A
// wait for the day budget is not the reviewer's: the time starts anew with the
// first look that the budget does not stop, or a review that waited until
// midnight would expire before it was ever asked for. The owner was told of the
// budget. It is a workflow of its own because no run is started and no model is
// chosen.
func CodexWorkflow(ctx workflow.Context, in Input) error {
	ctx = retried(ctx)
	deadline := workflow.Now(ctx).Add(CodexTime)
	verdict := workflow.GetSignalChannel(ctx, VerdictSignal)
	launched(ctx)   // the first look answers what came before it
	waited := false // for the budget, at the last look that worked
	for {
		var s Step
		if !workflow.Now(ctx).Before(deadline) {
			if err := workflow.ExecuteActivity(ctx, codexExpireActivity, in).Get(ctx, &s); err != nil {
				return fmt.Errorf("expire the codex review: %w", err)
			}
			if s.Outcome != Later && s.Outcome != Renewed {
				return afterOver(ctx, CodexWorkflowName, in)
			}
			if s.Outcome == Renewed {
				in.Renewals = s.Renewals
			}
			waited, deadline = s.Outcome == Later, workflow.Now(ctx).Add(CodexTime)
		}
		err := workflow.ExecuteActivity(ctx, codexLookActivity, in).Get(ctx, &s)
		switch {
		case temporal.IsCanceledError(err) || gone(err):
			return err
		case err != nil: // the next look may do better, and the deadline stands
			workflow.GetLogger(ctx).Error("look for a codex reviewer", "error", err)
		case s.Outcome == Over:
			return afterOver(ctx, CodexWorkflowName, in)
		case s.Outcome == Renewed: // the new request has its whole time
			in.Renewals = s.Renewals
			waited, deadline = false, workflow.Now(ctx).Add(CodexTime)
		case s.Outcome == Paused:
			deadline = workflow.Now(ctx).Add(CodexTime)
		case s.Outcome == Later || waited:
			waited, deadline = s.Outcome == Later, workflow.Now(ctx).Add(CodexTime)
		}
		if err = pause(ctx, verdict, min(deadline.Sub(workflow.Now(ctx)), codexLookEvery)); err != nil {
			return err
		}
	}
}

// pause waits for d, or less when a verdict comes.
func pause(ctx workflow.Context, verdict workflow.ReceiveChannel, d time.Duration) error {
	tctx, cancel := workflow.WithCancel(ctx)
	defer cancel()
	sel := workflow.NewSelector(ctx)
	sel.AddReceive(verdict, func(c workflow.ReceiveChannel, _ bool) { c.Receive(ctx, nil) })
	sel.AddFuture(workflow.NewTimer(tctx, d), func(workflow.Future) {})
	sel.Select(ctx)
	return ctx.Err()
}

// register registers the codex review; finish is the activity both kinds share.
func (c *Codex) register(w worker.Registry) {
	w.RegisterWorkflowWithOptions(CodexWorkflow, workflow.RegisterOptions{Name: CodexWorkflowName})
	w.RegisterActivityWithOptions(func(ctx context.Context, in Input) (s Step, err error) {
		err = withRecord(ctx, in, func(ctx context.Context, id bson.ObjectID) error { s, err = c.Look(ctx, id); return err })
		return asStep(s, err)
	}, activity.RegisterOptions{Name: codexLookActivity})
	w.RegisterActivityWithOptions(func(ctx context.Context, in Input) (s Step, err error) {
		err = withRecord(ctx, in, func(ctx context.Context, id bson.ObjectID) error { s, err = c.Expire(ctx, id); return err })
		return asStep(s, err)
	}, activity.RegisterOptions{Name: codexExpireActivity})
}
