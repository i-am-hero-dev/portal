package agentevent

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// Limits of the tenant-wide sessions list.
const (
	// RecentSessionsWindow: sessions with no event for longer are left out;
	// a week covers a session left open over a weekend.
	RecentSessionsWindow = 7 * 24 * time.Hour
	// MaxRecentSessions caps one list.
	MaxRecentSessions = 100
)

// RecentSessionStorage reads the tenant's hooked sessions. Tenant-scoped by
// ctx.
type RecentSessionStorage interface {
	// RecentSessions returns sessions whose last event is after since,
	// newest first, at most limit.
	RecentSessions(ctx context.Context, since time.Time, limit int) ([]model.Session, error)
	// SessionsByIDs returns the person's sessions with these ids; an unknown
	// one is left out.
	SessionsByIDs(ctx context.Context, ids []string) ([]model.Session, error)
	// SessionsHolding returns the person's sessions with these ids, and those
	// that may hold what is held under these actor ids: open ones first, then
	// the one active last. Session.Holds tells which holds what.
	SessionsHolding(ctx context.Context, ids, actorIDs []string) ([]model.Session, error)
	// FindSession returns ErrSessionNotFound for an unknown session.
	FindSession(ctx context.Context, sessionID string) (*model.Session, error)
	// SetTitle stores (or, when empty, removes) the owner's session title;
	// ErrSessionNotFound for an unknown session.
	SetTitle(ctx context.Context, sessionID, title string) error
	// ReleaseBinding unbinds the session from the task when it still holds
	// exactly that task (false: it holds another one or none by now).
	ReleaseBinding(ctx context.Context, sessionID string, taskID bson.ObjectID) (bool, error)
}

// StuckLimits reads the per-project silence limits of the tenant in ctx, so
// the sessions page labels a session with the same N the watchdog uses.
type StuckLimits interface {
	// StuckLimits returns a lookup by project key (default for unknown ones).
	StuckLimits(ctx context.Context) (func(projectKey string) time.Duration, error)
}

// HoldReader tells who holds tasks and who waits on the owner for them. The
// session row only records what a session was last bound to and which hook
// it sent last; the task itself (its claim and its open questions) is the
// authority. A row can outlive its claim, and a hook event can be missing.
type HoldReader interface {
	// TaskHolds maps task ids to their hold, scoped to the tenant in ctx.
	TaskHolds(ctx context.Context, taskIDs []bson.ObjectID) (map[bson.ObjectID]taskmodel.Hold, error)
}

// MachineReader tells when the runners of the tenant's machines last called
// the hub, so a session whose whole machine went quiet reads offline.
type MachineReader interface {
	// RunnersSeen maps a lower-case machine label to the newest last-seen
	// time of its runners, scoped to the tenant in ctx.
	RunnersSeen(ctx context.Context) (map[string]time.Time, error)
}

// SessionList is the tenant-wide "which Claude Code sessions are connected"
// view: the /sessions page and the list_sessions MCP tool.
type SessionList interface {
	// ListSessions returns the sessions of the last week with their state.
	ListSessions(ctx context.Context) ([]model.SessionRow, error)
	// SessionsWithProjects returns these sessions with their projects, however old.
	SessionsWithProjects(ctx context.Context, ids []string) ([]model.SessionRow, error)
	// GetSession returns one session with its state (ErrSessionNotFound).
	GetSession(ctx context.Context, sessionID string) (*model.SessionRow, error)
	// SetTitle sets the owner's name for a session; "" goes back to the
	// name Claude Code gave it.
	SetTitle(ctx context.Context, sessionID, title string) error
}
