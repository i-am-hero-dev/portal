package leave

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
	WorkflowName      = "tenants.leave"
	SweepWorkflowName = "tenants.leave_sweep"
	cleanName         = "tenants.leave_clean"
	forgetName        = "tenants.leave_forget"
	sweepName         = "tenants.leave_find"

	scheduleID = "tenants-leave-sweep"
	sweepEvery = 5 * time.Minute
	// settle outlives a request that was let in just before the membership
	// ended and may still take a claim or make a key.
	settle = time.Minute
)

// Workflow cleans up twice, settle apart, and then forgets the membership. The
// activities are tried until they succeed.
func Workflow(ctx workflow.Context, in Input) error {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 2 * time.Minute,
		RetryPolicy:         &temporal.RetryPolicy{InitialInterval: 2 * time.Second, BackoffCoefficient: 2, MaximumInterval: 5 * time.Minute},
	})
	if err := workflow.ExecuteActivity(ctx, cleanName, in).Get(ctx, nil); err != nil {
		return err
	}
	if err := workflow.Sleep(ctx, settle); err != nil {
		return err
	}
	if err := workflow.ExecuteActivity(ctx, cleanName, in).Get(ctx, nil); err != nil {
		return err
	}
	return workflow.ExecuteActivity(ctx, forgetName, in).Get(ctx, nil)
}

// SweepWorkflow starts the cleanups that the hub could not start.
func SweepWorkflow(ctx workflow.Context) error {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: time.Minute,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 3, InitialInterval: 5 * time.Second},
	})
	return workflow.ExecuteActivity(ctx, sweepName).Get(ctx, nil)
}

// Register registers both workflows and their activities on the waiter's worker.
func Register(w worker.Worker, c *Cleaner, s *Starter) {
	w.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	w.RegisterWorkflowWithOptions(SweepWorkflow, workflow.RegisterOptions{Name: SweepWorkflowName})
	w.RegisterActivityWithOptions(c.Clean, activity.RegisterOptions{Name: cleanName})
	w.RegisterActivityWithOptions(c.Forget, activity.RegisterOptions{Name: forgetName})
	w.RegisterActivityWithOptions(func(ctx context.Context) error { return Sweep(ctx, c.Rows, s.Start) }, activity.RegisterOptions{Name: sweepName})
}

// Sweep starts the cleanup of every ended membership that is still there.
func Sweep(ctx context.Context, rows Rows, start func(context.Context, Input) error) error {
	list, err := rows.Leaving(ctx)
	if err != nil {
		return err
	}
	var failed []error
	for i := range list {
		failed = append(failed, start(ctx, Input{TenantID: list[i].TenantID.Hex(), UserID: list[i].UserID.Hex()}))
	}
	return errors.Join(failed...)
}

// Starter starts the cleanup.
type Starter struct {
	tc    client.Client
	queue string
}

// NewStarter is a starter on the waiter's main task queue.
func NewStarter(tc client.Client, queue string) *Starter { return &Starter{tc: tc, queue: queue} }

// Start starts the cleanup without waiting for it. One that already runs for
// this person and tenant goes on, and no second one starts.
func (s *Starter) Start(ctx context.Context, in Input) error {
	_, err := s.tc.ExecuteWorkflow(ctx, client.StartWorkflowOptions{
		ID: "tenants-leave-" + in.TenantID + "-" + in.UserID, TaskQueue: s.queue,
		WorkflowIDConflictPolicy: enumspb.WORKFLOW_ID_CONFLICT_POLICY_USE_EXISTING,
	}, WorkflowName, in)
	if err != nil {
		return fmt.Errorf("start the cleanup after a member left: %w", err)
	}
	return nil
}

// EnsureSchedule creates the sweep's schedule once.
func EnsureSchedule(ctx context.Context, c client.Client, taskQueue string) error {
	_, err := c.ScheduleClient().Create(ctx, client.ScheduleOptions{
		ID:      scheduleID,
		Spec:    client.ScheduleSpec{Intervals: []client.ScheduleIntervalSpec{{Every: sweepEvery}}},
		Overlap: enumspb.SCHEDULE_OVERLAP_POLICY_SKIP,
		Action: &client.ScheduleWorkflowAction{
			ID: "tenants-leave-sweep-run", Workflow: SweepWorkflowName, TaskQueue: taskQueue, WorkflowExecutionTimeout: 4 * time.Minute,
		},
	})
	var exists *serviceerror.AlreadyExists
	if err != nil && !errors.As(err, &exists) && !errors.Is(err, temporal.ErrScheduleAlreadyRunning) {
		return fmt.Errorf("create the schedule of leaving members: %w", err)
	}
	return nil
}
