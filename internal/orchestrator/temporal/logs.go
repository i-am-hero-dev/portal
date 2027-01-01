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
)

// Names of the job that reads what the runs did.
const (
	LogsWorkflowName = "orchestrator.logs"
	LogsActivityName = "orchestrator.read_logs"
	logsScheduleID   = "orchestrator-logs"
	logsEvery        = time.Minute
)

// LogReader brings the logs of the runs up to date.
type LogReader interface {
	ReadLogs(ctx context.Context) error
}

// LogsWorkflow reads once. What fails is still open for the next minute.
func LogsWorkflow(ctx workflow.Context) error {
	ao := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 45 * time.Second,
		RetryPolicy:         &sdktemporal.RetryPolicy{MaximumAttempts: 1},
	})
	return workflow.ExecuteActivity(ao, LogsActivityName).Get(ao, nil)
}

// RegisterLogs registers the workflow and its activity.
func RegisterLogs(w worker.Registry, r LogReader) {
	w.RegisterWorkflowWithOptions(LogsWorkflow, workflow.RegisterOptions{Name: LogsWorkflowName})
	w.RegisterActivityWithOptions(func(ctx context.Context) error { return r.ReadLogs(ctx) }, activity.RegisterOptions{Name: LogsActivityName})
}

// EnsureLogsSchedule creates the schedule once; an existing one is left as it is.
func EnsureLogsSchedule(ctx context.Context, c client.Client, taskQueue string) error {
	return ensureSchedule(ctx, c, &client.ScheduleOptions{
		ID:      logsScheduleID,
		Spec:    client.ScheduleSpec{Intervals: []client.ScheduleIntervalSpec{{Every: logsEvery}}},
		Overlap: enumspb.SCHEDULE_OVERLAP_POLICY_SKIP,
		Action: &client.ScheduleWorkflowAction{
			ID: "orchestrator-logs-read", Workflow: LogsWorkflowName, TaskQueue: taskQueue, WorkflowExecutionTimeout: logsEvery,
		},
	})
}

func ensureSchedule(ctx context.Context, c client.Client, o *client.ScheduleOptions) error {
	_, err := c.ScheduleClient().Create(ctx, *o)
	var exists *serviceerror.AlreadyExists
	if err != nil && !errors.As(err, &exists) && !errors.Is(err, sdktemporal.ErrScheduleAlreadyRunning) {
		return fmt.Errorf("create the schedule %s: %w", o.ID, err)
	}
	return nil
}
