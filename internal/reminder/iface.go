// Package reminder provides recurring reminders on tasks.
//
// A reminder is a cron schedule attached to a task ("every Monday 9:00, ping
// me about HERO-12"). Each reminder becomes one Temporal Schedule; when it
// fires, the waiter sends the reminder by email or to a webhook, unless the
// task is already done.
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
	ErrReminderExists   = errx.Conflict("this reminder exists already")
	ErrInvalidCron      = errx.Validation("invalid cron expression (5 fields: minute hour day month weekday)")
	ErrInvalidChannel   = errx.Validation("invalid channel: must be email, webhook, telegram or session")
	ErrTelegramOff      = errx.Validation("telegram reminders are not configured")
	ErrInvalidTarget    = errx.Validation("invalid target: email needs an address, webhook an https URL on a public host")
	ErrMessageTooLong   = errx.Validation("message must be 1000 characters or less")
	ErrTooManyReminders = errx.Validation("a task can have at most 10 reminders")
	ErrSchedulerOff     = errx.Validation("reminders are unavailable: the scheduler (Temporal) is not connected")
	ErrSessionText      = errx.Validation("a session message needs text of 1 to 4000 characters")
	ErrSessionWhen      = errx.Validation("give exactly one of a time (at) or a cron expression")
	ErrAtNotFuture      = errx.Validation("the time must be in the future (RFC 3339, for example 2026-12-16T02:00:00Z)")
	ErrAtFormat         = errx.Validation("time must be RFC 3339 with a zone, for example 2026-12-16T02:00:00Z")
	ErrSessionNotFound  = errx.NotFound("session not found")
	ErrSessionProject   = errx.Conflict("this session does not work in the task's project, so nothing was scheduled")
	ErrStartByPerson    = errx.Forbidden("Only a signed-in member with access to all areas can let a message start a session. Untick the box to only send it.")
	ErrStartOnce        = errx.Validation("Only a message that is sent once can start a session.")
	ErrStartNoFolder    = errx.Validation("The folder or computer of that session is not known, so no new one can be started there. Untick the box to only send the message.")
	ErrStartNotAgent    = errx.Validation("To start a new session, this task needs the tag agent. Add it under Tags, or untick the box.")
	ErrSessionsOff      = errx.Validation("session messages are unavailable: sessions are not configured")
)

// CreateInput holds the data for a new reminder.
type CreateInput struct {
	TaskID  string
	Cron    string
	Channel string // email | webhook | telegram
	Target  string // email address or https URL; empty email target = the user's address
	Message string
	// At is the one-time moment (UTC) for a session message; empty when Cron is set.
	At *time.Time
	// SessionID names the target session (channel "session"); the rest of
	// the selector (name, folder, machine) is read from the stored session.
	SessionID string
	// StartIfNone starts a new session when none is live at that time.
	StartIfNone bool
	// ProjectOnly keeps the message inside the task's project: an agent
	// scheduled it. The owner's own messages go to any of their sessions.
	ProjectOnly bool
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
	// Disable switches a reminder off after a one-time run. Safe in
	// activities: a missing tenant is an error, not a panic.
	Disable(ctx context.Context, id bson.ObjectID) error
	// FindAllEnabled returns enabled reminders of all tenants (reconcile only).
	FindAllEnabled(ctx context.Context) ([]*model.Reminder, error)
	// ClaimOwner takes the right to tell the owner (Reminder.OwnerTold) and
	// reports whether this call got it; ReleaseOwner gives it back.
	ClaimOwner(ctx context.Context, id bson.ObjectID) (bool, error)
	ReleaseOwner(ctx context.Context, id bson.ObjectID) error
	EnsureIndexes(ctx context.Context) error
}

// Scheduler creates and removes the Temporal schedule behind a reminder.
type Scheduler interface {
	Upsert(ctx context.Context, r *model.Reminder) error
	Delete(ctx context.Context, reminderID string) error
}
