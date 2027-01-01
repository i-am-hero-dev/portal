package questiontriage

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
	"go.uber.org/zap"

	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/utc"
)

const (
	sweepScheduleID = "questiontriage-sweep"
	sweepEvery      = 5 * time.Minute
	// staleAfter is past the end of any run (workflowTimeout).
	staleAfter = 12 * time.Minute
)

// Sweeper sends questions stuck in triage to the owner: the hub died between
// storing and starting, a run timed out, or the switch was turned off with
// questions under way. It runs whatever the switch says and needs no model.
type Sweeper struct {
	Tasks Tasks
	Store StaleStore
	Log   *zap.Logger
}

// Run frees every stuck question; one that fails is tried again next time.
func (s *Sweeper) Run(ctx context.Context) error {
	stale, err := s.Store.StaleTriages(ctx, utc.Now().Add(-staleAfter))
	if err != nil {
		return err
	}
	var errs []error
	for i := range stale {
		q := &stale[i]
		tctx, err := actorCtx(ctx, q.TenantID, q.TaskID.Hex(), q.QuestionID)
		if err == nil {
			_, err = s.Tasks.SettleTriage(tctx, q.TaskID.Hex(), q.QuestionID, skipped("the sorting did not finish in time"))
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("task %s %s: %w", q.TaskID.Hex(), q.QuestionID, err))
			continue
		}
		logctx.L(tctx, s.Log).Warn("question stuck in triage sent to the owner", zap.String("taskID", q.TaskID.Hex()), zap.String("question", q.QuestionID))
	}
	return errors.Join(errs...)
}

// SweepWorkflow runs one pass.
func SweepWorkflow(ctx workflow.Context) error {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 2 * time.Minute,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 2, InitialInterval: 10 * time.Second},
	})
	return workflow.ExecuteActivity(ctx, SweepActivity).Get(ctx, nil)
}

// RegisterSweep registers the sweep on the waiter.
func RegisterSweep(w worker.Worker, s *Sweeper) {
	w.RegisterWorkflowWithOptions(SweepWorkflow, workflow.RegisterOptions{Name: SweepWorkflowName})
	w.RegisterActivityWithOptions(s.Run, activity.RegisterOptions{Name: SweepActivity})
}

// EnsureSchedule creates the sweep's schedule once; overlapping runs are skipped.
func EnsureSchedule(ctx context.Context, c client.Client, queue string) error {
	_, err := c.ScheduleClient().Create(ctx, client.ScheduleOptions{
		ID: sweepScheduleID, Overlap: enumspb.SCHEDULE_OVERLAP_POLICY_SKIP,
		Spec: client.ScheduleSpec{Intervals: []client.ScheduleIntervalSpec{{Every: sweepEvery}}},
		Action: &client.ScheduleWorkflowAction{
			ID: sweepScheduleID + "-run", Workflow: SweepWorkflowName, TaskQueue: queue, WorkflowExecutionTimeout: 5 * time.Minute,
		},
	})
	var exists *serviceerror.AlreadyExists
	if err != nil && !errors.As(err, &exists) && !errors.Is(err, temporal.ErrScheduleAlreadyRunning) {
		return fmt.Errorf("create question triage schedule: %w", err)
	}
	return nil
}
