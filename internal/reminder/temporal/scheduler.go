// Package temporal wires reminders to Temporal: one Schedule per reminder
// (hub side) and the workflow + activity that deliver it (waiter side).
package temporal

import (
	"context"
	"errors"
	"fmt"

	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/client"

	"iamhero.dev/internal/reminder"
	"iamhero.dev/internal/reminder/model"
)

// WorkflowName is the registered name of the reminder workflow.
const WorkflowName = "reminder.fire"

// FireInput is the workflow argument stored in each schedule.
type FireInput struct {
	ReminderID string `json:"reminderID"`
	TenantID   string `json:"tenantID"`
}

var _ reminder.Scheduler = (*Scheduler)(nil)

// Scheduler implements reminder.Scheduler with Temporal Schedules.
type Scheduler struct {
	client    client.Client
	taskQueue string
}

// NewScheduler creates the scheduler; taskQueue is the waiter's queue.
func NewScheduler(c client.Client, taskQueue string) *Scheduler {
	return &Scheduler{client: c, taskQueue: taskQueue}
}

// Upsert replaces the reminder's schedule (delete + create keeps it simple:
// cron and target are immutable after creation, only enabled toggles).
// A disabled reminder gets no schedule at all.
func (s *Scheduler) Upsert(ctx context.Context, r *model.Reminder) error {
	if r.IsOneTime() {
		return s.upsertOnce(ctx, r)
	}
	if err := s.Delete(ctx, r.ID.Hex()); err != nil {
		return err
	}
	if !r.Enabled {
		return nil
	}
	_, err := s.client.ScheduleClient().Create(ctx, client.ScheduleOptions{
		ID:   model.ScheduleID(r.ID.Hex()),
		Spec: client.ScheduleSpec{CronExpressions: []string{r.Cron}},
		Action: &client.ScheduleWorkflowAction{
			ID:        "reminder-run-" + r.ID.Hex(),
			Workflow:  WorkflowName,
			Args:      []any{FireInput{ReminderID: r.ID.Hex(), TenantID: r.TenantID}},
			TaskQueue: s.taskQueue,
		},
	})
	if err != nil {
		var invalid *serviceerror.InvalidArgument
		if errors.As(err, &invalid) {
			return reminder.ErrInvalidCron
		}
		return fmt.Errorf("create reminder schedule: %w", err)
	}
	return nil
}

// Delete removes the schedule and the pending one-time workflow; a missing
// one is not an error.
func (s *Scheduler) Delete(ctx context.Context, reminderID string) error {
	var notFound *serviceerror.NotFound
	err := s.client.ScheduleClient().GetHandle(ctx, model.ScheduleID(reminderID)).Delete(ctx)
	if err != nil && !errors.As(err, &notFound) {
		return fmt.Errorf("delete reminder schedule: %w", err)
	}
	err = s.client.TerminateWorkflow(ctx, model.OnceScheduleID(reminderID), "", "reminder removed")
	if err != nil && !errors.As(err, &notFound) {
		return fmt.Errorf("cancel one-time reminder: %w", err)
	}
	return nil
}
