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
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
)

// Related tasks are ranked in the background: a Temporal Schedule runs the
// refresh every few minutes, and get_task only reads the stored lists.
const (
	RelateWorkflowName = "embedding.relate_refresh"
	relateActivity     = "embedding.relate"
	relateScheduleID   = "embedding-relate"
	relateEvery        = 5 * time.Minute
)

// RelatedRefresher re-ranks the due related lists (embedding.Relater).
type RelatedRefresher interface {
	Refresh(ctx context.Context) (int, error)
}

// RelateRefresh runs one refresh.
func RelateRefresh(ctx workflow.Context) error {
	actx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 3 * time.Minute,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 2},
	})
	return workflow.ExecuteActivity(actx, relateActivity).Get(actx, nil)
}

// RegisterRelate registers the refresh workflow and its activity (waiter).
func RegisterRelate(w worker.Worker, r RelatedRefresher) {
	w.RegisterWorkflowWithOptions(RelateRefresh, workflow.RegisterOptions{Name: RelateWorkflowName})
	w.RegisterActivityWithOptions(func(ctx context.Context) error {
		n, err := r.Refresh(ctx)
		if n > 0 {
			activity.GetLogger(ctx).Info("related lists ranked", "tasks", n)
		}
		return err
	}, activity.RegisterOptions{Name: relateActivity})
}

// EnsureRelateSchedule creates the refresh schedule once; an existing one is
// left as it is. Overlapping runs are skipped.
func EnsureRelateSchedule(ctx context.Context, c client.Client, taskQueue string) error {
	_, err := c.ScheduleClient().Create(ctx, client.ScheduleOptions{
		ID:      relateScheduleID,
		Spec:    client.ScheduleSpec{Intervals: []client.ScheduleIntervalSpec{{Every: relateEvery}}},
		Overlap: enumspb.SCHEDULE_OVERLAP_POLICY_SKIP,
		Action: &client.ScheduleWorkflowAction{
			ID:                       "embedding-relate-run",
			Workflow:                 RelateWorkflowName,
			TaskQueue:                taskQueue,
			WorkflowExecutionTimeout: 5 * time.Minute,
		},
	})
	var exists *serviceerror.AlreadyExists
	if err != nil && !errors.As(err, &exists) && !errors.Is(err, temporal.ErrScheduleAlreadyRunning) {
		return fmt.Errorf("create related refresh schedule: %w", err)
	}
	return nil
}
