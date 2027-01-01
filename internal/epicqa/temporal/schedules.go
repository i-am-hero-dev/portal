package temporal

import (
	"context"
	"errors"
	"fmt"
	"time"

	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
)

// EnsureSweep creates the schedules of the drain and the scan, and brings one that an
// earlier build made to the interval and timeout of this one: Create alone leaves an
// existing schedule as it was.
func EnsureSweep(ctx context.Context, c client.Client, queue string) error {
	return errors.Join(
		ensureSchedule(ctx, c, sweepSchedule, SweepName, queue, sweepEvery),
		ensureSchedule(ctx, c, scanSchedule, ScanName, queue, scanEvery),
	)
}

func ensureSchedule(ctx context.Context, c client.Client, id, workflowName, queue string, every time.Duration) error {
	spec := client.ScheduleSpec{Intervals: []client.ScheduleIntervalSpec{{Every: every}}}
	action := &client.ScheduleWorkflowAction{ID: id + "-run", Workflow: workflowName, TaskQueue: queue, WorkflowExecutionTimeout: passTimeout}
	_, err := c.ScheduleClient().Create(ctx, client.ScheduleOptions{
		ID: id, Overlap: enumspb.SCHEDULE_OVERLAP_POLICY_SKIP, CatchupWindow: every, Spec: spec, Action: action,
	})
	var exists *serviceerror.AlreadyExists
	if err == nil {
		return nil
	}
	if !errors.As(err, &exists) && !errors.Is(err, temporal.ErrScheduleAlreadyRunning) {
		return fmt.Errorf("create the schedule %s: %w", id, err)
	}
	err = c.ScheduleClient().GetHandle(ctx, id).Update(ctx, client.ScheduleUpdateOptions{
		DoUpdate: func(in client.ScheduleUpdateInput) (*client.ScheduleUpdate, error) {
			s := in.Description.Schedule
			s.Spec, s.Action = &spec, action
			if s.Policy != nil {
				s.Policy.Overlap, s.Policy.CatchupWindow = enumspb.SCHEDULE_OVERLAP_POLICY_SKIP, every
			}
			return &client.ScheduleUpdate{Schedule: &s}, nil
		},
	})
	if err != nil {
		return fmt.Errorf("update the schedule %s: %w", id, err)
	}
	return nil
}
