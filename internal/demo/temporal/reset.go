// Package temporal runs the hourly reset of the shared demo (HERO-259) in the
// waiter. Every background job in iamhero is a Temporal workflow, so the
// reset is one too: a Schedule fires it at the top of every UTC hour, the
// workflow runs one activity, the activity calls demo.Resetter.Reset.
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
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
)

// Names shared by the waiter and tests.
const (
	WorkflowName  = "demo.reset"
	ResetActivity = "demo.reset_tenant"
	ScheduleID    = "demo-reset-hourly"
	// cronHourly is "minute 0 of every hour". Schedules run in UTC unless a
	// time zone is set, which matches demomode.NextReset (top of the UTC hour).
	cronHourly = "0 * * * *"
)

// Resetter is what the activity runs (demo.Resetter).
type Resetter interface {
	Reset(ctx context.Context) error
}

// Reset is the workflow: one activity. It is idempotent end to end (the
// activity wipes and re-seeds from scratch), so a retry after a crash half
// way, or two runs back to back, end in the same state.
func Reset(ctx workflow.Context) error {
	actx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 2 * time.Minute,
		// Retry until it works: a demo that stays dirty for hours is worse
		// than a few retries. The schedule's next tick also starts a fresh run.
		RetryPolicy: &temporal.RetryPolicy{
			InitialInterval: 5 * time.Second, BackoffCoefficient: 2, MaximumInterval: time.Minute, MaximumAttempts: 8,
		},
	})
	if err := workflow.ExecuteActivity(actx, ResetActivity).Get(actx, nil); err != nil {
		return fmt.Errorf("reset demo tenant: %w", err)
	}
	return nil
}

// Register registers the workflow and its activity on the waiter's worker.
func Register(w worker.Registry, r Resetter) {
	w.RegisterWorkflowWithOptions(Reset, workflow.RegisterOptions{Name: WorkflowName})
	w.RegisterActivityWithOptions(func(ctx context.Context) error {
		return r.Reset(ctx)
	}, activity.RegisterOptions{Name: ResetActivity})
}

// EnsureSchedule creates the hourly schedule once; an existing one is left as
// it is, so a waiter restart never doubles or moves it. A run that is still
// going when the next tick comes is skipped.
func EnsureSchedule(ctx context.Context, c client.Client, taskQueue string) error {
	_, err := c.ScheduleClient().Create(ctx, client.ScheduleOptions{
		ID:      ScheduleID,
		Spec:    client.ScheduleSpec{CronExpressions: []string{cronHourly}},
		Overlap: enumspb.SCHEDULE_OVERLAP_POLICY_SKIP,
		Action: &client.ScheduleWorkflowAction{
			ID:                       "demo-reset-run",
			Workflow:                 WorkflowName,
			TaskQueue:                taskQueue,
			WorkflowExecutionTimeout: 30 * time.Minute,
		},
	})
	var exists *serviceerror.AlreadyExists
	if err != nil && !errors.As(err, &exists) && !errors.Is(err, temporal.ErrScheduleAlreadyRunning) {
		return fmt.Errorf("create demo reset schedule: %w", err)
	}
	return nil
}
