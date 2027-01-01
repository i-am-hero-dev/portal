package temporal

import (
	"context"
	"errors"
	"fmt"

	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/client"

	"iamhero.dev/internal/reminder/model"
	"iamhero.dev/pkg/utc"
)

// upsertOnce starts the delayed workflow of a one-time reminder.
//
// Why a delayed workflow and not a Schedule: a Schedule is for repetition, and
// a calendar spec with a year still needs a limit and a clean-up afterwards,
// while "run once at T" is exactly StartDelay. The Temporal server keeps the
// timer, so it survives a worker or hub restart. The workflow ID is fixed per
// reminder and the conflict policy is "use existing", so the startup
// reconcile can call this again without starting a second one. A timer lost
// with a dev Temporal is re-created by that reconcile; a reminder whose time
// has passed meanwhile fires at once and the activity records it as missed.
// A disabled reminder just has its pending workflow cancelled.
func (s *Scheduler) upsertOnce(ctx context.Context, r *model.Reminder) error {
	if !r.Enabled {
		return s.Delete(ctx, r.ID.Hex())
	}
	delay := r.At.Sub(utc.Now())
	if delay < 0 {
		delay = 0
	}
	_, err := s.client.ExecuteWorkflow(ctx, client.StartWorkflowOptions{
		ID:                       model.OnceScheduleID(r.ID.Hex()),
		TaskQueue:                s.taskQueue,
		StartDelay:               delay,
		WorkflowIDConflictPolicy: enumspb.WORKFLOW_ID_CONFLICT_POLICY_USE_EXISTING,
	}, WorkflowName, FireInput{ReminderID: r.ID.Hex(), TenantID: r.TenantID})
	var started *serviceerror.WorkflowExecutionAlreadyStarted
	if err != nil && !errors.As(err, &started) {
		return fmt.Errorf("start one-time reminder: %w", err)
	}
	return nil
}
