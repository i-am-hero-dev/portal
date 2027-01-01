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

// Settle settles the split proposals still waiting for an answer (see
// Settler). The waiter starts it once at boot; it does nothing when none wait.
func Settle(ctx workflow.Context) error {
	actx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 5 * time.Minute,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 5, InitialInterval: 10 * time.Second, BackoffCoefficient: 2},
	})
	return workflow.ExecuteActivity(actx, SettleActivity).Get(actx, nil)
}

// RegisterSettle registers the settling workflow and its activity. It needs
// no model, so the waiter registers it whether or not prediction is on.
func RegisterSettle(w worker.Worker, s *Settler) {
	w.RegisterWorkflowWithOptions(Settle, workflow.RegisterOptions{Name: SettleWorkflow})
	w.RegisterActivityWithOptions(func(ctx context.Context) error { return s.Run(ctx) }, activity.RegisterOptions{Name: SettleActivity})
}

// Register registers the prediction workflow and its activities on the waiter.
func Register(w worker.Worker, p *Predictor) {
	w.RegisterWorkflowWithOptions(Predict, workflow.RegisterOptions{Name: PredictWorkflow})
	w.RegisterActivityWithOptions(func(ctx context.Context, in Input) error { return p.Run(ctx, in) }, activity.RegisterOptions{Name: PredictActivity})
	w.RegisterActivityWithOptions(func(ctx context.Context, in Input, why string) error { return p.Dropped(ctx, in, why) }, activity.RegisterOptions{Name: DropActivity})
}
