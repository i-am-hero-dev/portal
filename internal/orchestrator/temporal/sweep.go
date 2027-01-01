package temporal

import (
	"context"
	"time"

	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	sdktemporal "go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
)

// Names of the job that makes good a nudge that got lost.
const (
	SweepWorkflowName = "orchestrator.sweep"
	SweepActivityName = "orchestrator.nudge_all"
	sweepScheduleID   = "orchestrator-sweep"
	// sweepEvery is how long an orchestrator that was turned on, resumed or given another
	// limit while Temporal was away waits at most for its workflow, or for that to look.
	sweepEvery = 3 * time.Minute
	// sweepTime is less, so that one that hangs does not cost the next one.
	sweepTime = 2 * time.Minute
)

// SweepWorkflow nudges every active orchestrator once. One that has a workflow only
// looks, as after any event. What fails is tried again by the next sweep.
func SweepWorkflow(ctx workflow.Context) error {
	ao := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: time.Minute,
		RetryPolicy:         &sdktemporal.RetryPolicy{MaximumAttempts: 1},
	})
	return workflow.ExecuteActivity(ao, SweepActivityName).Get(ao, nil)
}

// RegisterSweep registers the workflow and its activity.
func RegisterSweep(w worker.Registry, n *Nudges) {
	w.RegisterWorkflowWithOptions(SweepWorkflow, workflow.RegisterOptions{Name: SweepWorkflowName})
	w.RegisterActivityWithOptions(func(ctx context.Context) error { return n.All(ctx) }, activity.RegisterOptions{Name: SweepActivityName})
}

// EnsureSweepSchedule creates the schedule once; an existing one is left as it is.
func EnsureSweepSchedule(ctx context.Context, c client.Client, taskQueue string) error {
	return ensureSchedule(ctx, c, &client.ScheduleOptions{
		ID:            sweepScheduleID,
		Spec:          client.ScheduleSpec{Intervals: []client.ScheduleIntervalSpec{{Every: sweepEvery}}},
		Overlap:       enumspb.SCHEDULE_OVERLAP_POLICY_SKIP,
		CatchupWindow: sweepEvery, // after an outage one sweep is enough
		Action: &client.ScheduleWorkflowAction{
			ID: "orchestrator-sweep-run", Workflow: SweepWorkflowName, TaskQueue: taskQueue, WorkflowExecutionTimeout: sweepTime,
		},
	})
}
