// Package reminder provides recurring reminders on tasks.
//
// A reminder is a cron schedule attached to a task ("every Monday 9:00, ping
// me about HERO-12"). Each reminder becomes one Temporal Schedule; when it
// fires, the waiter sends the reminder by email or to a webhook, unless the
// task is already done. Ported from gandalf's todo reminders (ADR-060),
// minus Slack, which iamhero does not have.
package reminder

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/reminder/model"
	"iamhero.dev/pkg/errx"
)

// Domain errors.
var (
	ErrReminderNotFound = errx.NotFound("reminder not found")
	ErrInvalidCron      = errx.Validation("invalid cron expression (5 fields: minute hour day month weekday)")
	ErrInvalidChannel   = errx.Validation("invalid channel: must be email, webhook or telegram")
	ErrTelegramOff      = errx.Validation("telegram reminders are not configured")
	ErrInvalidTarget    = errx.Validation("invalid target: email needs an address, webhook an https URL on a public host")
	ErrMessageTooLong   = errx.Validation("message must be 1000 characters or less")
	ErrTooManyReminders = errx.Validation("a task can have at most 10 reminders")
	ErrSchedulerOff     = errx.Validation("reminders are unavailable: the scheduler (Temporal) is not connected")
)

// CreateInput holds the data for a new reminder.
type CreateInput struct {
	TaskID  string
	Cron    string
	Channel string // email | webhook | telegram
	Target  string // email address or https URL; empty email target = the user's address
	Message string
}

// Service manages reminders for the current user.
type Service interface {
	Create(ctx context.Context, in *CreateInput) (*model.Reminder, error)
	ListByTask(ctx context.Context, taskID string) ([]*model.Reminder, error)
	SetEnabled(ctx context.Context, id string, enabled bool) (*model.Reminder, error)
	Delete(ctx context.Context, id string) error
	// Reconcile makes sure every enabled reminder has a schedule; used at
	// startup because a dev Temporal keeps schedules in memory only.
	Reconcile(ctx context.Context) error
}

// Storage persists reminders in "task_reminders".
type Storage interface {
	Create(ctx context.Context, r *model.Reminder) error
	FindByID(ctx context.Context, id bson.ObjectID) (*model.Reminder, error)
	FindByTask(ctx context.Context, taskID bson.ObjectID) ([]*model.Reminder, error)
	SetEnabled(ctx context.Context, id bson.ObjectID, enabled bool) error
	Delete(ctx context.Context, id bson.ObjectID) error
	// RecordRun stores the outcome of one firing (tenant-scoped via ctx).
	RecordRun(ctx context.Context, id bson.ObjectID, at time.Time, status string, failed bool) error
	// FindAllEnabled returns enabled reminders of all tenants (reconcile only).
	FindAllEnabled(ctx context.Context) ([]*model.Reminder, error)
	EnsureIndexes(ctx context.Context) error
}

// Scheduler creates and removes the Temporal schedule behind a reminder.
type Scheduler interface {
	Upsert(ctx context.Context, r *model.Reminder) error
	Delete(ctx context.Context, reminderID string) error
}
