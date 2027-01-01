package spend

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/agentevent/model"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/spend/model"
)

// HourStore is what the hourly roll-up writes to (spend storage). Replace
// returns the projects whose numbers it changed.
type HourStore interface {
	Replace(ctx context.Context, source string, rows []model.HourSpend) ([]bson.ObjectID, error)
	Projects(ctx context.Context, taskIDs []bson.ObjectID) (map[bson.ObjectID]bson.ObjectID, error)
	Mark(ctx context.Context, kind string) (model.Mark, error)
	SetMark(ctx context.Context, kind string, m model.Mark) error
}

// HourReader is what the chart of the project page reads.
type HourReader interface {
	Bars(ctx context.Context, projectID bson.ObjectID, from, to time.Time, unit string, loc *time.Location) ([]model.TaskBar, error)
}

// SessionHours sums the session part of each task's rows; a task without rows
// is missing.
type SessionHours interface {
	SessionSums(ctx context.Context, taskIDs []bson.ObjectID) (map[bson.ObjectID]model.HourSpend, error)
	// Mark says how far the roll-up that writes the rows has read.
	Mark(ctx context.Context, kind string) (model.Mark, error)
}

// TaskSessions is what the spend of one task is read from.
type TaskSessions interface {
	// TaskSessions is what each session did for the task, by session id. A
	// session without rows is missing.
	TaskSessions(ctx context.Context, taskID bson.ObjectID) (map[string]model.SessionSpend, error)
	// Mark says how far the roll-up that writes the rows has read.
	Mark(ctx context.Context, kind string) (model.Mark, error)
}

// Announcer tells the open pages of a project that its spend changed.
type Announcer interface {
	SpendChanged(ctx context.Context, tenantID string, projectID bson.ObjectID)
}

// ChangedRuns lists the runs whose price was written from one moment to
// another, both included; a zero until is "up to now" (runner storage).
type ChangedRuns interface {
	CostChanged(ctx context.Context, from, until time.Time) ([]*runnermodel.Run, error)
}

// ChangedSessions lists the sessions with usage written from one moment to
// another, like ChangedRuns, and splits one of them by
// task and hour (agentevent storage).
type ChangedSessions interface {
	UsageChanged(ctx context.Context, from, until time.Time) ([]eventmodel.ChangedSession, error)
	HoursOfSession(ctx context.Context, sessionID string) ([]eventmodel.TaskHour, error)
}
