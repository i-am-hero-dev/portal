package mergeclose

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
	sweepWorkflow = "mergeclose.daily"
	findActivity  = "mergeclose.find_open"
	noteActivity  = "mergeclose.note_closed"
	sweepSchedule = "mergeclose-daily"
	sweepEvery    = 24 * time.Hour
	// holdEnds is how long the hub gets to end the holds of the answered questions, and the
	// look that follows to close the task. A close that comes later is noted by the next pass.
	holdEnds = 2 * time.Minute
)

// SweepWorkflow looks at every task that is merged, deployed and open. A task that cannot
// be looked at does not stop the others.
func SweepWorkflow(ctx workflow.Context) error {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 2 * time.Minute,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 5, InitialInterval: 5 * time.Second, BackoffCoefficient: 2},
	})
	var found []Found
	if err := workflow.ExecuteActivity(ctx, findActivity).Get(ctx, &found); err != nil {
		return fmt.Errorf("find the merged tasks that are open: %w", err)
	}
	for _, f := range found {
		if err := workflow.ExecuteActivity(ctx, ActivityName, Input{TenantID: f.TenantID, TaskID: f.TaskID, Say: true}).Get(ctx, nil); err != nil {
			workflow.GetLogger(ctx).Warn("a merged task was not looked at", "task", f.Key, "error", err)
		}
	}
	if len(found) > 0 {
		if err := workflow.Sleep(ctx, holdEnds); err != nil {
			return fmt.Errorf("wait for the ends of holds: %w", err)
		}
	}
	// Also when nothing was found: a hold of an earlier pass may have ended since.
	if err := workflow.ExecuteActivity(ctx, noteActivity).Get(ctx, nil); err != nil {
		return fmt.Errorf("note what was closed: %w", err)
	}
	return nil
}

// RegisterSweep registers the daily pass next to Register, whose activity it uses.
func RegisterSweep(w worker.Worker, s *Sweep) {
	w.RegisterWorkflowWithOptions(SweepWorkflow, workflow.RegisterOptions{Name: sweepWorkflow})
	w.RegisterActivityWithOptions(s.Find, activity.RegisterOptions{Name: findActivity})
	w.RegisterActivityWithOptions(s.Note, activity.RegisterOptions{Name: noteActivity})
}

// EnsureSweep creates the schedule once, with a first pass at once; overlapping runs are
// skipped.
func EnsureSweep(ctx context.Context, c client.Client, queue string) error {
	_, err := c.ScheduleClient().Create(ctx, client.ScheduleOptions{
		ID: sweepSchedule, Overlap: enumspb.SCHEDULE_OVERLAP_POLICY_SKIP,
		CatchupWindow: sweepEvery, TriggerImmediately: true,
		Spec: client.ScheduleSpec{Intervals: []client.ScheduleIntervalSpec{{Every: sweepEvery}}},
		Action: &client.ScheduleWorkflowAction{
			ID: sweepSchedule + "-run", Workflow: sweepWorkflow, TaskQueue: queue, WorkflowExecutionTimeout: sweepEvery / 2,
		},
	})
	var exists *serviceerror.AlreadyExists
	if err != nil && !errors.As(err, &exists) && !errors.Is(err, temporal.ErrScheduleAlreadyRunning) {
		return fmt.Errorf("create the schedule of the daily look at merged tasks: %w", err)
	}
	return nil
}
