package taskreview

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

// The two scheduled jobs. Both are Temporal Schedules that start a one-step
// workflow in the waiter, like the inbox triage sweep.
const (
	RecheckWorkflowName = "TaskReviewRecheck"
	DigestWorkflowName  = "TaskReviewDigest"
	recheckActivity     = "TaskReviewRecheckRun"
	digestActivity      = "TaskReviewDigestRun"
	recheckScheduleID   = "taskreview-recheck"
	digestScheduleID    = "taskreview-digest"
	recheckEvery        = 15 * time.Minute
	// digestCron is 07:00 UTC every day.
	digestCron = "0 7 * * *"
)

// RecheckWorkflow runs one pass of the second look at tasks whose PRD changed.
func RecheckWorkflow(ctx workflow.Context) error {
	return oneStep(ctx, recheckActivity, 10*time.Minute)
}

// DigestWorkflow writes the daily note.
func DigestWorkflow(ctx workflow.Context) error {
	return oneStep(ctx, digestActivity, 2*time.Minute)
}

func oneStep(ctx workflow.Context, name string, timeout time.Duration) error {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: timeout,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 3, InitialInterval: 30 * time.Second},
	})
	return workflow.ExecuteActivity(ctx, name).Get(ctx, nil)
}

// RegisterScheduled registers the two jobs on the waiter.
func RegisterScheduled(w worker.Worker, c *Rechecker, d *Digest) {
	w.RegisterWorkflowWithOptions(RecheckWorkflow, workflow.RegisterOptions{Name: RecheckWorkflowName})
	w.RegisterWorkflowWithOptions(DigestWorkflow, workflow.RegisterOptions{Name: DigestWorkflowName})
	w.RegisterActivityWithOptions(func(ctx context.Context) error {
		_, err := c.Run(ctx)
		return err
	}, activity.RegisterOptions{Name: recheckActivity})
	w.RegisterActivityWithOptions(func(ctx context.Context) error {
		_, err := d.Run(ctx)
		return err
	}, activity.RegisterOptions{Name: digestActivity})
}

// EnsureSchedules creates both schedules once; overlapping runs are skipped.
func EnsureSchedules(ctx context.Context, c client.Client, taskQueue string) error {
	jobs := []struct {
		id, workflow string
		spec         client.ScheduleSpec
	}{
		{recheckScheduleID, RecheckWorkflowName, client.ScheduleSpec{Intervals: []client.ScheduleIntervalSpec{{Every: recheckEvery}}}},
		{digestScheduleID, DigestWorkflowName, client.ScheduleSpec{CronExpressions: []string{digestCron}}},
	}
	for i := range jobs {
		j := &jobs[i]
		_, err := c.ScheduleClient().Create(ctx, client.ScheduleOptions{
			ID: j.id, Spec: j.spec, Overlap: enumspb.SCHEDULE_OVERLAP_POLICY_SKIP,
			Action: &client.ScheduleWorkflowAction{
				ID: j.id + "-run", Workflow: j.workflow, TaskQueue: taskQueue, WorkflowExecutionTimeout: 30 * time.Minute,
			},
		})
		var exists *serviceerror.AlreadyExists
		if err != nil && !errors.As(err, &exists) && !errors.Is(err, temporal.ErrScheduleAlreadyRunning) {
			return fmt.Errorf("create schedule %s: %w", j.id, err)
		}
	}
	return nil
}
