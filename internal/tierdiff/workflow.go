package tierdiff

import (
	"context"
	"fmt"
	"time"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
)

// Names registered on the waiter's main task queue.
const (
	WorkflowName        = "tierdiff.record"
	ActivityName        = "tierdiff.read_and_record"
	UnavailableActivity = "tierdiff.record_unavailable"
)

// Workflow reads the diff and completes the hand-over's actual tier. A GitHub
// failure that may pass is retried; when the reads keep failing, the actual
// tier is recorded as unavailable (once: the record is bound to the hand-over),
// so the task never stays pending for good.
func Workflow(ctx workflow.Context, in Input) error {
	read := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 2 * time.Minute,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 4, InitialInterval: 5 * time.Second, BackoffCoefficient: 2},
	})
	err := workflow.ExecuteActivity(read, ActivityName, in).Get(read, nil)
	if err == nil {
		return nil
	}
	why := "GitHub could not be read after several tries: " + err.Error()
	fallback := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: time.Minute,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 5, InitialInterval: 5 * time.Second, BackoffCoefficient: 2},
	})
	if ferr := workflow.ExecuteActivity(fallback, UnavailableActivity, in, why).Get(fallback, nil); ferr != nil {
		return fmt.Errorf("record unavailable tier: %w (after: %v)", ferr, err)
	}
	return nil
}

// Register registers the workflow and its activities on the waiter's worker.
func Register(w worker.Worker, a *Activity) {
	w.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	w.RegisterActivityWithOptions(func(ctx context.Context, in Input) error {
		return a.Run(ctx, in)
	}, activity.RegisterOptions{Name: ActivityName})
	w.RegisterActivityWithOptions(func(ctx context.Context, in Input, why string) error {
		return a.RecordUnavailable(ctx, in, why)
	}, activity.RegisterOptions{Name: UnavailableActivity})
}
