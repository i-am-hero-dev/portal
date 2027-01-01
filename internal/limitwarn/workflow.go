package limitwarn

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

	"iamhero.dev/pkg/logctx"
)

// Names on the waiter's main task queue. The sweep runs on a Temporal Schedule
// like every other background job: no in-process timer.
const (
	WorkflowName = "limitwarn.sweep"
	ActivityName = "limitwarn.sweep_all"
	scheduleID   = "limitwarn-sweep"
	sweepEvery   = 10 * time.Minute
)

// Workflow runs one sweep. The activity is idempotent: the push state decides
// what is due, so a retry after a crash never sends the same push twice.
func Workflow(ctx workflow.Context) error {
	ao := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 2 * time.Minute,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 3, InitialInterval: 10 * time.Second},
	})
	return workflow.ExecuteActivity(ao, ActivityName).Get(ao, nil)
}

// Register registers the workflow and its activity on the waiter's worker.
func Register(w worker.Worker, s *Service) {
	w.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	w.RegisterActivityWithOptions(func(ctx context.Context) error {
		n, err := s.Sweep(ctx)
		if err != nil {
			return err
		}
		logctx.L(ctx, s.Log).Info("limit warning sweep", zap.Int("pushes", n))
		return nil
	}, activity.RegisterOptions{Name: ActivityName})
}

// EnsureSchedule creates the schedule once; an existing one is left as it is.
// Overlapping runs are skipped.
func EnsureSchedule(ctx context.Context, c client.Client, taskQueue string) error {
	_, err := c.ScheduleClient().Create(ctx, client.ScheduleOptions{
		ID:      scheduleID,
		Spec:    client.ScheduleSpec{Intervals: []client.ScheduleIntervalSpec{{Every: sweepEvery}}},
		Overlap: enumspb.SCHEDULE_OVERLAP_POLICY_SKIP,
		Action: &client.ScheduleWorkflowAction{
			ID:                       "limitwarn-sweep-run",
			Workflow:                 WorkflowName,
			TaskQueue:                taskQueue,
			WorkflowExecutionTimeout: 8 * time.Minute,
		},
	})
	var exists *serviceerror.AlreadyExists
	if err != nil && !errors.As(err, &exists) && !errors.Is(err, temporal.ErrScheduleAlreadyRunning) {
		return fmt.Errorf("create limit warning schedule: %w", err)
	}
	return nil
}
