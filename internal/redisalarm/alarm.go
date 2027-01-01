// Package redisalarm says in the waiter's log, every minute, that Redis is near its memory
// limit: at the limit it refuses writes, and sign-in with them.
package redisalarm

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
	"go.uber.org/zap"

	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/redismem"
)

// Names on the waiter's main task queue.
const (
	WorkflowName = "redis.memory_alarm"
	ActivityName = "redis.memory_check"
	scheduleID   = "redis-memory-alarm"
	every        = time.Minute
)

// Workflow runs one check. No retry: the next minute checks again.
func Workflow(ctx workflow.Context) error {
	ao := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 30 * time.Second,
		RetryPolicy:         &sdktemporal.RetryPolicy{MaximumAttempts: 1},
	})
	return workflow.ExecuteActivity(ao, ActivityName).Get(ao, nil)
}

// Register registers the workflow and its activity on the waiter's worker.
func Register(w worker.Worker, c redismem.Client, log *zap.Logger) {
	w.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	w.RegisterActivityWithOptions(func(ctx context.Context) error {
		Check(ctx, c, log)
		return nil
	}, activity.RegisterOptions{Name: ActivityName})
}

// Check reads the memory once and logs what needs a look.
func Check(ctx context.Context, c redismem.Client, log *zap.Logger) {
	switch r := redismem.Read(ctx, c); r.State {
	case redismem.High:
		logctx.L(ctx, log).Error("redis memory is above 80% of its limit", zap.Int64("used_memory", r.Used), zap.Int64("maxmemory", r.Max))
	case redismem.Unknown:
		logctx.L(ctx, log).Warn("redis memory could not be read", zap.Error(r.Err))
	}
}

// EnsureSchedule creates the every-minute schedule once; an existing one is left as it is.
func EnsureSchedule(ctx context.Context, c client.Client, taskQueue string) error {
	_, err := c.ScheduleClient().Create(ctx, client.ScheduleOptions{
		ID:      scheduleID,
		Spec:    client.ScheduleSpec{Intervals: []client.ScheduleIntervalSpec{{Every: every}}},
		Overlap: enumspb.SCHEDULE_OVERLAP_POLICY_SKIP,
		// A missed minute says nothing new.
		CatchupWindow: every,
		Action: &client.ScheduleWorkflowAction{
			ID:                       scheduleID + "-run",
			Workflow:                 WorkflowName,
			TaskQueue:                taskQueue,
			WorkflowExecutionTimeout: every,
		},
	})
	var exists *serviceerror.AlreadyExists
	if err != nil && !errors.As(err, &exists) && !errors.Is(err, sdktemporal.ErrScheduleAlreadyRunning) {
		return fmt.Errorf("create redis memory schedule: %w", err)
	}
	return nil
}
