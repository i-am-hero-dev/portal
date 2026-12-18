package agentevent

import (
	"context"
	"time"

	"iamhero.dev/internal/agentevent/model"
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
	// FindSession returns ErrSessionNotFound for an unknown session.
	FindSession(ctx context.Context, sessionID string) (*model.Session, error)
	// SetTitle stores (or, when empty, removes) the owner's session title;
	// ErrSessionNotFound for an unknown session.
	SetTitle(ctx context.Context, sessionID, title string) error
}

// SessionList is the tenant-wide "which Claude Code sessions are connected"
// view: the /sessions page and the list_sessions MCP tool.
type SessionList interface {
	// ListSessions returns the sessions of the last week with their state.
	ListSessions(ctx context.Context) ([]model.SessionRow, error)
	// GetSession returns one session with its state (ErrSessionNotFound).
	GetSession(ctx context.Context, sessionID string) (*model.SessionRow, error)
	// SetTitle sets the owner's name for a session; "" goes back to the
	// name Claude Code gave it.
	SetTitle(ctx context.Context, sessionID, title string) error
}
