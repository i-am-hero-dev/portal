package temporal

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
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

// The sweep fills vectors proactively: a Temporal Schedule runs it every
// minute, it finds tasks whose vector is missing or stale (new task, edited
// title or description) and starts EmbedTasks per tenant. Requests never
// trigger embedding.
const (
	SweepWorkflowName = "embedding.sweep"
	findStaleActivity = "embedding.find_stale"
	sweepScheduleID   = "embedding-sweep"
	sweepEvery        = time.Minute
)

// StaleFinder lists stale tasks grouped by tenant (embedding.Sweeper).
type StaleFinder interface {
	Stale(ctx context.Context) ([]Input, error)
}

// EmbedWorkflowID is one id per tenant: a tenant has at most one EmbedTasks
// running, so overlapping sweeps never embed the same batch twice. The tenant
// id is hashed so it does not show in Temporal's UI.
func EmbedWorkflowID(tenantID string) string {
	sum := sha256.Sum256([]byte(tenantID))
	return "embed-" + hex.EncodeToString(sum[:8])
}

// Sweep finds stale tasks and starts EmbedTasks for each tenant as an
// abandoned child (the sweep does not wait for it). A tenant whose EmbedTasks
// is still running is skipped; the next sweep picks up what is left.
func Sweep(ctx workflow.Context) error {
	actx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 30 * time.Second,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 2},
	})
	var inputs []Input
	if err := workflow.ExecuteActivity(actx, findStaleActivity).Get(actx, &inputs); err != nil {
		return fmt.Errorf("find stale tasks: %w", err)
	}
	log := workflow.GetLogger(ctx)
	for _, in := range inputs {
		cctx := workflow.WithChildOptions(ctx, workflow.ChildWorkflowOptions{
			WorkflowID:               EmbedWorkflowID(in.TenantID),
			ParentClosePolicy:        enumspb.PARENT_CLOSE_POLICY_ABANDON,
			WorkflowExecutionTimeout: 24 * time.Hour,
		})
		child := workflow.ExecuteChildWorkflow(cctx, WorkflowName, in)
		// Wait only until the child has started, so it survives the sweep's end.
		if err := child.GetChildWorkflowExecution().Get(ctx, nil); err != nil {
			if temporal.IsWorkflowExecutionAlreadyStartedError(err) {
				continue // still embedding this tenant
			}
			log.Warn("start embedding for a tenant", "error", err.Error())
			continue
		}
		log.Info("embedding started", "tasks", len(in.Items))
	}
	return nil
}

// RegisterSweep registers the sweep workflow and its activity (waiter).
func RegisterSweep(w worker.Worker, f StaleFinder) {
	w.RegisterWorkflowWithOptions(Sweep, workflow.RegisterOptions{Name: SweepWorkflowName})
	w.RegisterActivityWithOptions(func(ctx context.Context) ([]Input, error) {
		return f.Stale(ctx)
	}, activity.RegisterOptions{Name: findStaleActivity})
}

// EnsureSweepSchedule creates the every-minute schedule once; an existing one
// is left as it is. Overlapping runs are skipped.
func EnsureSweepSchedule(ctx context.Context, c client.Client, taskQueue string) error {
	_, err := c.ScheduleClient().Create(ctx, client.ScheduleOptions{
		ID:      sweepScheduleID,
		Spec:    client.ScheduleSpec{Intervals: []client.ScheduleIntervalSpec{{Every: sweepEvery}}},
		Overlap: enumspb.SCHEDULE_OVERLAP_POLICY_SKIP,
		Action: &client.ScheduleWorkflowAction{
			ID:                       "embedding-sweep-run",
			Workflow:                 SweepWorkflowName,
			TaskQueue:                taskQueue,
			WorkflowExecutionTimeout: 5 * time.Minute,
		},
	})
	var exists *serviceerror.AlreadyExists
	if err != nil && !errors.As(err, &exists) && !errors.Is(err, temporal.ErrScheduleAlreadyRunning) {
		return fmt.Errorf("create embedding sweep schedule: %w", err)
	}
	return nil
}
