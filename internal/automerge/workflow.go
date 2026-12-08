package automerge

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
	WorkflowName = "automerge.pr"
	ActivityName = "automerge.check_and_merge"
)

// Retry of a "wait" verdict: a pending check normally ends with its own
// check_run event (which starts a new workflow), so this loop only covers
// what no event announces: GitHub still computing mergeable_state, and two
// check runs finishing in the same second. It is bounded on purpose.
const (
	waitEvery = 20 * time.Second
	waitTries = 4
)

// Workflow runs the activity until it says anything but wait. One workflow
// per (task, PR, head sha): the id is made by the Starter, so a redelivered
// webhook joins the running one.
func Workflow(ctx workflow.Context, in Input) (Result, error) {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: time.Minute,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 5, InitialInterval: 5 * time.Second, BackoffCoefficient: 2},
	})
	var res Result
	for try := range waitTries {
		if err := workflow.ExecuteActivity(ctx, ActivityName, in).Get(ctx, &res); err != nil {
			return res, fmt.Errorf("auto-merge PR #%d: %w", in.PR, err)
		}
		if res.Action != ActionWait || try == waitTries-1 {
			return res, nil
		}
		if err := workflow.Sleep(ctx, waitEvery); err != nil {
			return res, fmt.Errorf("auto-merge wait: %w", err)
		}
	}
	return res, nil
}

// Register registers the workflow and its activity on the waiter's worker.
func Register(w worker.Worker, a *Activity) {
	w.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	w.RegisterActivityWithOptions(func(ctx context.Context, in Input) (Result, error) {
		return a.Run(ctx, in)
	}, activityOptions())
}

// activityOptions names the activity (also used by tests).
func activityOptions() activity.RegisterOptions {
	return activity.RegisterOptions{Name: ActivityName}
}
