// Package temporal runs the hourly spend roll-up on a Temporal Schedule in
// the waiter, so no page request ever sums it.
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

// Names on the waiter's main task queue.
const (
	WorkflowName = "spend.hours"
	ActivityName = "spend.hours_rollup"
	scheduleID   = "spend-hours"
	every        = time.Minute
)

// Rollup makes one pass over what changed (spend service).
type Rollup interface {
	Run(ctx context.Context, beat func()) error
}

// Workflow makes one pass. The first one reads everything there is, so it may
// take minutes; it stores how far it got, and a retry goes on from there.
func Workflow(ctx workflow.Context) error {
	ao := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 20 * time.Minute,
		HeartbeatTimeout:    2 * time.Minute,
		RetryPolicy:         &sdktemporal.RetryPolicy{MaximumAttempts: 3, InitialInterval: 10 * time.Second},
	})
	return workflow.ExecuteActivity(ao, ActivityName).Get(ao, nil)
}

// Register registers the workflow and its activity.
func Register(w worker.Worker, r Rollup) {
	w.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	w.RegisterActivityWithOptions(func(ctx context.Context) error {
		return r.Run(ctx, func() { activity.RecordHeartbeat(ctx) })
	}, activity.RegisterOptions{Name: ActivityName})
}

// EnsureSchedule creates the every-minute schedule once; an existing one is
// left as it is. Overlapping runs are skipped.
func EnsureSchedule(ctx context.Context, c client.Client, taskQueue string) error {
	_, err := c.ScheduleClient().Create(ctx, client.ScheduleOptions{
		ID:      scheduleID,
		Spec:    client.ScheduleSpec{Intervals: []client.ScheduleIntervalSpec{{Every: every}}},
		Overlap: enumspb.SCHEDULE_OVERLAP_POLICY_SKIP,
		Action: &client.ScheduleWorkflowAction{
			ID:                       "spend-hours-run",
			Workflow:                 WorkflowName,
			TaskQueue:                taskQueue,
			WorkflowExecutionTimeout: time.Hour,
		},
	})
	var exists *serviceerror.AlreadyExists
	if err != nil && !errors.As(err, &exists) && !errors.Is(err, sdktemporal.ErrScheduleAlreadyRunning) {
		return fmt.Errorf("create spend hours schedule: %w", err)
	}
	return nil
}
