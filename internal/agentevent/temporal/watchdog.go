// Package temporal runs the session watchdog on a Temporal Schedule in the
// waiter: no in-process ticker, so a restart never loses or doubles a run.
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
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent/service"
	"iamhero.dev/pkg/logctx"
)

// Names on the waiter's main task queue.
const (
	WorkflowName = "agentevent.watchdog"
	ActivityName = "agentevent.watchdog_sweep"
	scheduleID   = "agentevent-watchdog"
	sweepEvery   = time.Minute
)

// Workflow runs one sweep. The activity is idempotent (episodes are keyed by
// session and last event, pushes are claimed first), so a retry is safe.
func Workflow(ctx workflow.Context) error {
	ao := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 45 * time.Second,
		RetryPolicy:         &sdktemporal.RetryPolicy{MaximumAttempts: 2, InitialInterval: 5 * time.Second},
	})
	return workflow.ExecuteActivity(ao, ActivityName).Get(ao, nil)
}

// Register registers the workflow and its activity on the waiter's worker.
func Register(w worker.Worker, wd *service.Watchdog, log *zap.Logger) {
	w.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	w.RegisterActivityWithOptions(func(ctx context.Context) error {
		res, err := wd.Sweep(ctx)
		if err != nil {
			return err
		}
		if res.Opened+res.Closed+res.Notified > 0 {
			logctx.L(ctx, log).Info("session watchdog", zap.Int("opened", res.Opened), zap.Int("closed", res.Closed), zap.Int("notified", res.Notified))
		}
		return nil
	}, activity.RegisterOptions{Name: ActivityName})
}

// EnsureSchedule creates the every-minute schedule once; an existing one is
// left as it is. Overlapping runs are skipped.
func EnsureSchedule(ctx context.Context, c client.Client, taskQueue string) error {
	_, err := c.ScheduleClient().Create(ctx, client.ScheduleOptions{
		ID:      scheduleID,
		Spec:    client.ScheduleSpec{Intervals: []client.ScheduleIntervalSpec{{Every: sweepEvery}}},
		Overlap: enumspb.SCHEDULE_OVERLAP_POLICY_SKIP,
		Action: &client.ScheduleWorkflowAction{
			ID:                       "agentevent-watchdog-run",
			Workflow:                 WorkflowName,
			TaskQueue:                taskQueue,
			WorkflowExecutionTimeout: 2 * time.Minute,
		},
	})
	var exists *serviceerror.AlreadyExists
	if err != nil && !errors.As(err, &exists) && !errors.Is(err, sdktemporal.ErrScheduleAlreadyRunning) {
		return fmt.Errorf("create session watchdog schedule: %w", err)
	}
	return nil
}
