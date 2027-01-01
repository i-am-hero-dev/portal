package agentevent

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/model"
	runnermodel "iamhero.dev/internal/runner/model"
)

// Limits of the Sessions page.
const (
	// HostedWindow: a hosted run that ended earlier is not listed.
	HostedWindow = 24 * time.Hour
	// MaxHosted caps the listed runs that nobody heard of in the last hour.
	MaxHosted = 60
	// SessionLogLines is how many tool calls an opened session shows.
	SessionLogLines = 50
)

// Board is everything the Sessions page lists.
type Board struct {
	Now  time.Time
	Rows []model.BoardRow
	// Runs are the agents that a runner hosts, live or lately ended.
	Runs []*runnermodel.Run
}

// BoardStorage reads what was counted of the sessions, and the log of one.
type BoardStorage interface {
	// ActivityOf returns the strips of the person's sessions up to now.
	ActivityOf(ctx context.Context, sessionIDs []string, now time.Time) (map[string]model.ActivityStrip, error)
	// SessionEvents returns the newest events of a session that are work.
	SessionEvents(ctx context.Context, sessionID string, limit int) ([]model.Event, error)
}

// SessionRoles reads what the orchestrators of the tenant use each session for.
type SessionRoles interface {
	SessionRoles(ctx context.Context) (model.Roles, error)
}

// ProjectKeys reads the keys of the tenant's projects.
type ProjectKeys interface {
	ProjectKeys(ctx context.Context) (map[bson.ObjectID]string, error)
}

// HostedRuns reads the runs whose agent a runner hosts.
type HostedRuns interface {
	// RecentHosted returns the runs of a project ("" = of all) that are live or
	// were heard of since recent, and up to limit older ones back to since.
	RecentHosted(ctx context.Context, project string, recent, since time.Time, limit int64) ([]*runnermodel.Run, error)
	Get(ctx context.Context, tenantID string, id bson.ObjectID) (*runnermodel.Run, error)
}

// HostedCalls reads the newest tool calls of a hosted run and their answers.
type HostedCalls interface {
	RecentCalls(ctx context.Context, runID bson.ObjectID, limit int) ([]runnermodel.SessionEvent, error)
}

// SessionBoard is the read side of the Sessions page.
type SessionBoard interface {
	// Board lists the sessions and the hosted runs of a project, "" of all.
	Board(ctx context.Context, project string) (*Board, error)
	// Session returns one session with its latest work, the newest first.
	Session(ctx context.Context, sessionID string) (*model.BoardRow, []model.Activity, error)
	// HostedRun is Session for a run of the person in ctx.
	HostedRun(ctx context.Context, id bson.ObjectID) (*runnermodel.Run, []model.Activity, error)
}
