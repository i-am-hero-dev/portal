package rulescheck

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
)

// Names on the waiter's main task queue.
const (
	ExpireWorkflow = "rulescheck.expire"
	expireActivity = "rulescheck.expire_silent"
	scheduleID     = "rulescheck-expire"
)

// Workflow ends the silent tries once. The writes are conditional, so a retry charges nothing twice.
func Workflow(ctx workflow.Context) error {
	ao := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 30 * time.Second,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 3},
	})
	return workflow.ExecuteActivity(ao, expireActivity).Get(ao, nil)
}

// Register registers the workflow and its activity on the waiter's worker.
func Register(w worker.Worker, s *Service) {
	w.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: ExpireWorkflow})
	w.RegisterActivityWithOptions(func(ctx context.Context) error { return s.Expire(ctx) },
		activity.RegisterOptions{Name: expireActivity})
}

// EnsureSchedule creates the schedule once; an existing one is left as it is.
func EnsureSchedule(ctx context.Context, c client.Client, taskQueue string) error {
	_, err := c.ScheduleClient().Create(ctx, client.ScheduleOptions{
		ID:      scheduleID,
		Spec:    client.ScheduleSpec{Intervals: []client.ScheduleIntervalSpec{{Every: time.Minute}}},
		Overlap: enumspb.SCHEDULE_OVERLAP_POLICY_SKIP,
		Action: &client.ScheduleWorkflowAction{
			ID: "rulescheck-expire-run", Workflow: ExpireWorkflow, TaskQueue: taskQueue,
			WorkflowExecutionTimeout: 5 * time.Minute,
		},
	})
	var exists *serviceerror.AlreadyExists
	if err != nil && !errors.As(err, &exists) && !errors.Is(err, temporal.ErrScheduleAlreadyRunning) {
		return fmt.Errorf("create the schedule of code-rules check expiry: %w", err)
	}
	return nil
}
