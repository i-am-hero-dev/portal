package tierpredict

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

const (
	sweepScheduleID = "tierpredict-sweep"
	sweepEvery      = 15 * time.Minute
)

// Sweep runs one pass of the Sweeper.
func Sweep(ctx workflow.Context) error {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 5 * time.Minute,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 2, InitialInterval: 30 * time.Second},
	})
	return workflow.ExecuteActivity(ctx, SweepActivity).Get(ctx, nil)
}

// RegisterSweep registers the sweep. The waiter registers it with prediction
// off too, so that a schedule from before finds its workflow.
func RegisterSweep(w worker.Registry, s *Sweeper) {
	w.RegisterWorkflowWithOptions(Sweep, workflow.RegisterOptions{Name: SweepName})
	w.RegisterActivityWithOptions(func(ctx context.Context) error { return s.Run(ctx) }, activity.RegisterOptions{Name: SweepActivity})
}

// EnsureSweepSchedule creates the schedule once; overlapping passes are skipped.
func EnsureSweepSchedule(ctx context.Context, c client.Client, queue string) error {
	_, err := c.ScheduleClient().Create(ctx, client.ScheduleOptions{
		ID: sweepScheduleID, Overlap: enumspb.SCHEDULE_OVERLAP_POLICY_SKIP,
		Spec: client.ScheduleSpec{Intervals: []client.ScheduleIntervalSpec{{Every: sweepEvery}}},
		Action: &client.ScheduleWorkflowAction{
			ID: sweepScheduleID + "-run", Workflow: SweepName, TaskQueue: queue, WorkflowExecutionTimeout: 14 * time.Minute,
		},
	})
	var exists *serviceerror.AlreadyExists
	if err != nil && !errors.As(err, &exists) && !errors.Is(err, temporal.ErrScheduleAlreadyRunning) {
		return fmt.Errorf("create tier prediction sweep schedule: %w", err)
	}
	return nil
}
