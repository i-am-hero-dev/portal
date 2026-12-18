package tierpredict

import (
	"context"
	"time"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
)

// Predict runs the prediction. The model call may take a while and may fail
// for reasons that pass, so it is retried; when the retries run out the run is
// dropped (once, bound to its Gen) so nothing waits on it for good.
func Predict(ctx workflow.Context, in Input) error {
	call := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 3 * time.Minute,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 4, InitialInterval: 10 * time.Second, BackoffCoefficient: 2},
	})
	err := workflow.ExecuteActivity(call, PredictActivity, in).Get(call, nil)
	if err == nil {
		return nil
	}
	fallback := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: time.Minute,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 5, InitialInterval: 5 * time.Second, BackoffCoefficient: 2},
	})
	return workflow.ExecuteActivity(fallback, DropActivity, in, "the model could not be used: "+err.Error()).Get(fallback, nil)
}

// Accept creates the subtasks of an accepted split. The activity is safe to
// run again, so a generous retry covers a database that is briefly away.
func Accept(ctx workflow.Context, in Input) error {
	actx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 2 * time.Minute,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 6, InitialInterval: 5 * time.Second, BackoffCoefficient: 2},
	})
	return workflow.ExecuteActivity(actx, AcceptActivity, in).Get(actx, nil)
}

// Register registers both workflows and their activities on the waiter.
func Register(w worker.Worker, p *Predictor, a *Accepter) {
	w.RegisterWorkflowWithOptions(Predict, workflow.RegisterOptions{Name: PredictWorkflow})
	w.RegisterWorkflowWithOptions(Accept, workflow.RegisterOptions{Name: AcceptWorkflow})
	w.RegisterActivityWithOptions(func(ctx context.Context, in Input) error { return p.Run(ctx, in) }, activity.RegisterOptions{Name: PredictActivity})
	w.RegisterActivityWithOptions(func(ctx context.Context, in Input, why string) error { return p.Dropped(ctx, in, why) }, activity.RegisterOptions{Name: DropActivity})
	w.RegisterActivityWithOptions(func(ctx context.Context, in Input) error { return a.Run(ctx, in) }, activity.RegisterOptions{Name: AcceptActivity})
}
