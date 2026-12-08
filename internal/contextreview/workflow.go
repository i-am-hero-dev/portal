package contextreview

import (
	"context"
	"errors"
	"fmt"
	"time"

	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
	"go.uber.org/zap"
)

// Names on the waiter's worker.
const (
	WorkflowName   = "contextreview.review"
	reviewActivity = "contextreview.review_one"
)

// Workflow runs the one activity. Retries are for crashes and a down
// database; the activity handles model failures itself.
func Workflow(ctx workflow.Context, in Input) error {
	actx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: time.Minute,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 3},
	})
	if err := workflow.ExecuteActivity(actx, reviewActivity, in).Get(actx, nil); err != nil {
		return fmt.Errorf("review context %s: %w", in.Name, err)
	}
	return nil
}

// Register adds the workflow and its activity to the waiter's worker.
func Register(w worker.Worker, r *Reviewer) {
	w.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	w.RegisterActivityWithOptions(r.Review, activity.RegisterOptions{Name: reviewActivity})
}

// Starter returns the hook the registry calls after a context was created
// or described. It starts the workflow and does not wait; a failure to start
// only costs the proposal, so it is logged. One workflow id per context: a
// second start while one runs is refused by Temporal and ignored here.
func Starter(c client.Client, taskQueue string, log *zap.Logger) func(ctx context.Context, tenantID, name string) {
	return func(ctx context.Context, tenantID, name string) {
		_, err := c.ExecuteWorkflow(ctx, client.StartWorkflowOptions{
			ID:                    "context-review-" + tenantID + "-" + name,
			TaskQueue:             taskQueue,
			WorkflowIDReusePolicy: enumspb.WORKFLOW_ID_REUSE_POLICY_ALLOW_DUPLICATE,
		}, WorkflowName, Input{TenantID: tenantID, Name: name})
		var started *serviceerror.WorkflowExecutionAlreadyStarted
		if err != nil && !errors.As(err, &started) {
			log.Warn("start context review", zap.String("context", name), zap.Error(err))
		}
	}
}
