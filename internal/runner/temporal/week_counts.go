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

// Names of the weekly count on the waiter's main task queue.
const (
	WeekCountsWorkflowName = "runner.week_counts"
	WeekCountsActivityName = "runner.week_counts_recount"
	weekCountsScheduleID   = "runner-week-counts"
	weekCountsEvery        = 5 * time.Minute
)

// WeekCounter counts runner-hosted sessions by week and stores the result.
type WeekCounter interface {
	Recount(ctx context.Context) error
}

// WeekCountsWorkflow counts once. Each count replaces the stored numbers, so
// a retry is safe.
func WeekCountsWorkflow(ctx workflow.Context) error {
	ao := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: time.Minute,
		RetryPolicy:         &sdktemporal.RetryPolicy{MaximumAttempts: 3, InitialInterval: 10 * time.Second},
	})
	return workflow.ExecuteActivity(ao, WeekCountsActivityName).Get(ao, nil)
}

// RegisterWeekCounts registers the workflow and its activity.
func RegisterWeekCounts(w worker.Worker, c WeekCounter) {
	w.RegisterWorkflowWithOptions(WeekCountsWorkflow, workflow.RegisterOptions{Name: WeekCountsWorkflowName})
	w.RegisterActivityWithOptions(c.Recount, activity.RegisterOptions{Name: WeekCountsActivityName})
}

// EnsureWeekCountsSchedule creates the schedule once; an existing one is left
// as it is. Overlapping runs are skipped.
func EnsureWeekCountsSchedule(ctx context.Context, c client.Client, taskQueue string) error {
	_, err := c.ScheduleClient().Create(ctx, client.ScheduleOptions{
		ID:      weekCountsScheduleID,
		Spec:    client.ScheduleSpec{Intervals: []client.ScheduleIntervalSpec{{Every: weekCountsEvery}}},
		Overlap: enumspb.SCHEDULE_OVERLAP_POLICY_SKIP,
		Action: &client.ScheduleWorkflowAction{
			ID:                       "runner-week-counts-run",
			Workflow:                 WeekCountsWorkflowName,
			TaskQueue:                taskQueue,
			WorkflowExecutionTimeout: 4 * time.Minute,
		},
	})
	var exists *serviceerror.AlreadyExists
	if err != nil && !errors.As(err, &exists) && !errors.Is(err, sdktemporal.ErrScheduleAlreadyRunning) {
		return fmt.Errorf("create runner week counts schedule: %w", err)
	}
	return nil
}
