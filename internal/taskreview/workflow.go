package taskreview

import (
	"context"
	"time"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
)

// Review runs one review. The model call may take a while and may fail for
// reasons that pass, so it is retried; when the retries run out the task is
// let through (once, bound to the run's Gen) so nothing waits on it for good.
func Review(ctx workflow.Context, in Input) error {
	call := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 3 * time.Minute,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 3, InitialInterval: 10 * time.Second, BackoffCoefficient: 2},
	})
	err := workflow.ExecuteActivity(call, ReviewActivity, in).Get(call, nil)
	if err == nil {
		return nil
	}
	fallback := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: time.Minute,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 5, InitialInterval: 5 * time.Second, BackoffCoefficient: 2},
	})
	return workflow.ExecuteActivity(fallback, UnavailableActivity, in, err.Error()).Get(fallback, nil)
}

// Register registers the workflow and its activities on the waiter.
func Register(w worker.Worker, r *Reviewer) {
	w.RegisterWorkflowWithOptions(Review, workflow.RegisterOptions{Name: WorkflowName})
	w.RegisterActivityWithOptions(func(ctx context.Context, in Input) error { return r.Run(ctx, in) }, activity.RegisterOptions{Name: ReviewActivity})
	w.RegisterActivityWithOptions(func(ctx context.Context, in Input, why string) error { return r.Unavailable(ctx, in, why) }, activity.RegisterOptions{Name: UnavailableActivity})
}
