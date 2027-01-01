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

// Names of the job that frees urgent tasks whose claim only waits.
const (
	WaitsWorkflowName = "orchestrator.release_waits"
	WaitsActivityName = "orchestrator.release_waiting_claims"
	waitsScheduleID   = "orchestrator-release-waits"
	// waitsEvery and waitsTime together are the 5 minutes in which such a task is free.
	waitsEvery = 3 * time.Minute
	waitsTime  = 2 * time.Minute
)

// Waits releases every claim that waited too long; claimwaits.Releaser is one.
type Waits interface {
	Run(ctx context.Context) error
}

// WaitsWorkflow runs it once. What fails is tried again by the next one.
func WaitsWorkflow(ctx workflow.Context) error {
	ao := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: time.Minute,
		RetryPolicy:         &sdktemporal.RetryPolicy{MaximumAttempts: 1},
	})
	return workflow.ExecuteActivity(ao, WaitsActivityName).Get(ao, nil)
}

// RegisterWaits registers the workflow and its activity.
func RegisterWaits(w worker.Registry, r Waits) {
	w.RegisterWorkflowWithOptions(WaitsWorkflow, workflow.RegisterOptions{Name: WaitsWorkflowName})
	w.RegisterActivityWithOptions(func(ctx context.Context) error { return r.Run(ctx) }, activity.RegisterOptions{Name: WaitsActivityName})
}

// EnsureWaitsSchedule creates the schedule once; an existing one is left as it is.
func EnsureWaitsSchedule(ctx context.Context, c client.Client, taskQueue string) error {
	return ensureSchedule(ctx, c, &client.ScheduleOptions{
		ID:            waitsScheduleID,
		Spec:          client.ScheduleSpec{Intervals: []client.ScheduleIntervalSpec{{Every: waitsEvery}}},
		Overlap:       enumspb.SCHEDULE_OVERLAP_POLICY_SKIP,
		CatchupWindow: waitsEvery, // after an outage one is enough
		Action: &client.ScheduleWorkflowAction{
			ID: "orchestrator-release-waits-run", Workflow: WaitsWorkflowName, TaskQueue: taskQueue, WorkflowExecutionTimeout: waitsTime,
		},
	})
}
