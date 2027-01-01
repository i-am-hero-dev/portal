// Package temporal — workflow.go defines the reminder workflow and activity.
package temporal

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
	"go.uber.org/zap"

	"iamhero.dev/internal/reminder"
	"iamhero.dev/internal/reminder/model"
	"iamhero.dev/internal/reminder/sender"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// activityName is the registered name of the delivery activity.
const activityName = "reminder.deliver"

// FireWorkflow runs one firing: a single activity with a few retries.
func FireWorkflow(ctx workflow.Context, in FireInput) error {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 30 * time.Second,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 3, InitialInterval: 10 * time.Second},
	})
	return workflow.ExecuteActivity(ctx, activityName, in).Get(ctx, nil)
}

// Activities delivers reminders.
type Activities struct {
	reminders reminder.Storage
	tasks     task.Storage
	sender    *sender.Sender
	log       *zap.Logger
	// sessions and sessionSender deliver "session" reminders (WithSessions).
	sessions      SessionDirectory
	sessionSender SessionSender
	starter       SessionStarter
	wakes         *WakeDelivery
	pub           Publisher
	// now is the time source; utc.Now unless a test replaces it.
	now func() time.Time
}

// NewActivities creates the activities; all arguments are required.
func NewActivities(r reminder.Storage, t task.Storage, s *sender.Sender, log *zap.Logger) *Activities {
	return &Activities{reminders: r, tasks: t, sender: s, log: log.Named("reminder"), now: utc.Now}
}

// Register registers the workflow and activity on the worker.
func (a *Activities) Register(w worker.Worker) {
	w.RegisterWorkflowWithOptions(FireWorkflow, workflow.RegisterOptions{Name: WorkflowName})
	w.RegisterActivityWithOptions(a.Deliver, activity.RegisterOptions{Name: activityName})
}

// Deliver loads the reminder and its task, skips it when the reminder is off
// or the task is done/deleted, otherwise sends it and records the outcome.
// Idempotent enough for retries: re-sending a reminder is harmless.
func (a *Activities) Deliver(ctx context.Context, in FireInput) error {
	if in.TenantID == "" {
		return temporal.NewNonRetryableApplicationError("missing tenant", "BadInput", nil)
	}
	ctx = tenant.Set(ctx, in.TenantID)
	id, err := bson.ObjectIDFromHex(in.ReminderID)
	if err != nil {
		return temporal.NewNonRetryableApplicationError("bad reminder id", "BadInput", err)
	}
	r, err := a.reminders.FindByID(ctx, id)
	if errors.Is(err, reminder.ErrReminderNotFound) {
		return nil // deleted after the schedule fired
	}
	if err != nil {
		return err
	}
	now := a.now()
	// A one-time reminder that already ran keeps its result: a retry or a
	// re-created timer must neither resend nor overwrite "sent".
	if r.IsOneTime() && r.LastRunAt != nil {
		return nil
	}
	if !r.Enabled {
		return a.record(ctx, r, now, model.StatusSkippedDisable, false)
	}
	t, err := a.tasks.FindByID(ctx, r.TaskID)
	if errors.Is(err, task.ErrTaskNotFound) || (err == nil && taskmodel.IsClosed(t.Status)) {
		return a.finish(ctx, r, now, model.StatusSkippedDone)
	}
	if err != nil {
		return fmt.Errorf("load task for reminder: %w", err)
	}
	if r.Channel == model.ChannelWake {
		return a.deliverWake(ctx, r, t, now)
	}
	if r.Channel == model.ChannelSession {
		return a.deliverSession(ctx, r, t, now)
	}
	if sendErr := a.sender.Send(ctx, r, t, now); sendErr != nil {
		if recErr := a.record(ctx, r, now, "failed: "+sendErr.Error(), true); recErr != nil {
			logctx.L(ctx, a.log).Warn("record failed reminder run", zap.Error(recErr))
		}
		return sendErr
	}
	logctx.L(ctx, a.log).Info("reminder sent", zap.String("reminderID", in.ReminderID), zap.String("task", t.Key), zap.String("channel", r.Channel))
	return a.record(ctx, r, now, model.StatusSent, false)
}

func (a *Activities) record(ctx context.Context, r *model.Reminder, at time.Time, status string, failed bool) error {
	if err := a.reminders.RecordRun(ctx, r.ID, at, status, failed); err != nil {
		return fmt.Errorf("record reminder run: %w", err)
	}
	return nil
}
