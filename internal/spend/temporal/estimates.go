package temporal

import (
	"context"
	"errors"
	"fmt"
	"time"

	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	sdktemporal "go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
)

// Names of the cost estimates on the waiter's main task queue.
const (
	EstimatesWorkflowName = "spend.estimates"
	EstimatesActivityName = "spend.estimates_count"
	estimatesScheduleID   = "spend-estimates"
	// EstimatesEvery: the median of many done tasks moves slowly.
	EstimatesEvery = 10 * time.Minute
)

// Estimator counts the estimates of every project (spend service).
type Estimator interface {
	Run(ctx context.Context, beat func()) error
}

// EstimatesWorkflow counts once. A count that fails leaves the last numbers;
// the next one starts from the beginning.
func EstimatesWorkflow(ctx workflow.Context) error {
	ao := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 10 * time.Minute,
		HeartbeatTimeout:    2 * time.Minute,
		RetryPolicy:         &sdktemporal.RetryPolicy{MaximumAttempts: 3, InitialInterval: 10 * time.Second},
	})
	return workflow.ExecuteActivity(ao, EstimatesActivityName).Get(ao, nil)
}

// RegisterEstimates registers the workflow and its activity.
func RegisterEstimates(w worker.Worker, e Estimator) {
	w.RegisterWorkflowWithOptions(EstimatesWorkflow, workflow.RegisterOptions{Name: EstimatesWorkflowName})
	w.RegisterActivityWithOptions(func(ctx context.Context) error {
		return e.Run(ctx, func() { activity.RecordHeartbeat(ctx) })
	}, activity.RegisterOptions{Name: EstimatesActivityName})
}

// EnsureEstimatesSchedule creates the schedule once; an existing one is left
// as it is. It counts at once when created. Overlapping runs are skipped.
func EnsureEstimatesSchedule(ctx context.Context, c client.Client, taskQueue string) error {
	_, err := c.ScheduleClient().Create(ctx, client.ScheduleOptions{
		ID:                 estimatesScheduleID,
		Spec:               client.ScheduleSpec{Intervals: []client.ScheduleIntervalSpec{{Every: EstimatesEvery}}},
		Overlap:            enumspb.SCHEDULE_OVERLAP_POLICY_SKIP,
		TriggerImmediately: true,
		Action: &client.ScheduleWorkflowAction{
			ID:                       "spend-estimates-run",
			Workflow:                 EstimatesWorkflowName,
			TaskQueue:                taskQueue,
			WorkflowExecutionTimeout: time.Hour,
		},
	})
	var exists *serviceerror.AlreadyExists
	if err != nil && !errors.As(err, &exists) && !errors.Is(err, sdktemporal.ErrScheduleAlreadyRunning) {
		return fmt.Errorf("create spend estimates schedule: %w", err)
	}
	return nil
}
