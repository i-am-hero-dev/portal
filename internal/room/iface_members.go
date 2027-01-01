package room

import (
	"context"
	"time"

	"iamhero.dev/internal/room/model"
)

// MembershipStorage keeps joins, leaves and the notification throttle.
// Every method is tenant-scoped by ctx.
type MembershipStorage interface {
	// SetMembership stores that the session joined (joined true) or left the
	// room; one record per session and room.
	SetMembership(ctx context.Context, room, session string, joined bool, at time.Time) error
	// RoomMemberships lists the joins and leaves of a room.
	RoomMemberships(ctx context.Context, room string) ([]model.Membership, error)
	// SessionMemberships lists the joins and leaves of a session.
	SessionMemberships(ctx context.Context, session string) ([]model.Membership, error)
	// TakeNotice reserves the one notification a session may get from a room
	// per window: it returns true and records now when the last one is older
	// than window (or there is none), false when it is not.
	TakeNotice(ctx context.Context, session, room string, now time.Time, window time.Duration) (bool, error)
}

// Activity says which sessions are active in a room: the routing and claim
// data of the agent sessions. It does not know about joins or about whether
// a session is still open; the service adds both.
type Activity interface {
	// RoomSessions returns the sessions active in the room since the time:
	// for a project room those that held one of its tasks or worked in its
	// repos or folders, for a task room those that hold or held the task.
	RoomSessions(ctx context.Context, ref model.Ref, since time.Time) ([]model.Hit, error)
	// SessionRooms returns the rooms the session is active in since the time.
	SessionRooms(ctx context.Context, session string, since time.Time) ([]model.Hit, error)
}

// Sessions looks sessions up.
type Sessions interface {
	// Session returns one session; errx.NotFound when there is none.
	Session(ctx context.Context, id string) (*model.SessionInfo, error)
	// ByID returns those of the sessions that exist, by id, with one read
	// however many there are.
	ByID(ctx context.Context, ids []string) (map[string]model.SessionInfo, error)
	// Recent lists the sessions seen in the last days, for resolving a
	// mention.
	Recent(ctx context.Context) ([]model.SessionInfo, error)
}

// Notifier hands a notification to a session: the session-message path, so
// the runner relay delivers it after the session's current turn.
type Notifier interface {
	NotifyRoom(ctx context.Context, sessionID, text, by, roomName string) error
}

// NoticeWindow is the throttle: one notification per room and session in
// this time.
const NoticeWindow = 10 * time.Minute

// OwnerInput is a line the owner says; it is always a request.
type OwnerInput struct {
	Room string
	Text string
	// Author is the owner's label; empty means "owner".
	Author string
}
