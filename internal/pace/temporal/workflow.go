// Package temporal counts the pace of the projects in the background: one workflow per
// tenant, started once a day and after a deploy or a rollback of production.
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
	sdktemporal "go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
)

// Names on the waiter's main task queue.
const (
	WorkflowName      = "pace.count"
	DailyWorkflowName = "pace.daily"
	countActivity     = "pace.count_projects"
	startAllActivity  = "pace.start_all"
	againSignal       = "again"
	scheduleID        = "pace-daily"
	// dailyCron is early in the UTC day, which a row belongs to.
	dailyCron = "20 0 * * *"
	// maxCounts keeps the history of a tenant that never rests short.
	maxCounts = 100
)

// Input is whose projects are counted.
type Input struct {
	TenantID string `json:"tenantID"`
}

// WorkflowID is one id per tenant, so a tenant never has two counts at once.
func WorkflowID(tenantID string) string {
	sum := sha256.Sum256([]byte(tenantID))
	return "pace-count-" + hex.EncodeToString(sum[:8])
}

// Workflow counts the projects of a tenant. Every start is also a signal: those that
// arrive during a count, however many, cause one more count after it.
func Workflow(ctx workflow.Context, in Input) error {
	again := workflow.GetSignalChannel(ctx, againSignal)
	actx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 15 * time.Minute,
		HeartbeatTimeout:    2 * time.Minute,
		RetryPolicy: &sdktemporal.RetryPolicy{
			InitialInterval: 10 * time.Second, BackoffCoefficient: 2, MaximumInterval: 10 * time.Minute, MaximumAttempts: 5,
		},
	})
	for n := 1; ; n++ {
		for again.ReceiveAsync(nil) { //nolint:revive // the count below covers all that came so far
		}
		err := workflow.ExecuteActivity(actx, countActivity, in).Get(actx, nil)
		if !again.ReceiveAsync(nil) {
			return err
		}
		if n == maxCounts {
			return workflow.NewContinueAsNewError(ctx, WorkflowName, in)
		}
	}
}

// Daily starts a count for every tenant.
func Daily(ctx workflow.Context) error {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 5 * time.Minute,
		RetryPolicy:         &sdktemporal.RetryPolicy{InitialInterval: 30 * time.Second, MaximumAttempts: 5},
	})
	return workflow.ExecuteActivity(ctx, startAllActivity).Get(ctx, nil)
}

// Register registers the workflows and activities on the waiter's worker.
func Register(w worker.Registry, a *Activity) {
	w.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	w.RegisterWorkflowWithOptions(Daily, workflow.RegisterOptions{Name: DailyWorkflowName})
	w.RegisterActivityWithOptions(a.Count, activity.RegisterOptions{Name: countActivity})
	w.RegisterActivityWithOptions(a.StartAll, activity.RegisterOptions{Name: startAllActivity})
}

// EnsureSchedule creates the daily schedule once; an existing one is left as it is.
func EnsureSchedule(ctx context.Context, c client.Client, taskQueue string) error {
	_, err := c.ScheduleClient().Create(ctx, client.ScheduleOptions{
		ID:      scheduleID,
		Spec:    client.ScheduleSpec{CronExpressions: []string{dailyCron}},
		Overlap: enumspb.SCHEDULE_OVERLAP_POLICY_SKIP,
		Action: &client.ScheduleWorkflowAction{
			ID: scheduleID + "-run", Workflow: DailyWorkflowName, TaskQueue: taskQueue, WorkflowExecutionTimeout: time.Hour,
		},
	})
	var exists *serviceerror.AlreadyExists
	if err != nil && !errors.As(err, &exists) && !errors.Is(err, sdktemporal.ErrScheduleAlreadyRunning) {
		return fmt.Errorf("create the daily pace schedule: %w", err)
	}
	return nil
}
