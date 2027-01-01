// Package room is an IRC-like log per project or task: a room is
// "#<PROJECT_KEY>" or "#<TASK_KEY>", it is never created, and it exists as
// long as the project or task is visible to the caller. Agents and the owner
// say lines in it; the log is kept for reading by anyone who may see the
// project or task.
package room

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/room/model"
)

// Storage persists lines. Every method is tenant-scoped by ctx.
type Storage interface {
	MembershipStorage
	MembershipStorage
	// Insert stores a line.
	Insert(ctx context.Context, l *model.Line) error
	// Find loads one line of a room (errx.NotFound when missing).
	Find(ctx context.Context, room string, id bson.ObjectID) (*model.Line, error)
	// MarkDelivered records that the full text of an owner line was queued
	// for the session.
	MarkDelivered(ctx context.Context, room string, id bson.ObjectID, session string) error
	// Newest returns the newest limit lines of a room, oldest first.
	Newest(ctx context.Context, room string, limit int) ([]model.Line, error)
	// After returns up to limit lines that came after the given line,
	// oldest first.
	After(ctx context.Context, room string, after *model.Line, limit int) ([]model.Line, error)

	// Cursor returns how far a session read a room (errx.NotFound when it
	// never did).
	Cursor(ctx context.Context, session, room string) (*model.Cursor, error)
	// SetCursor moves the session's read position in the room to the line.
	SetCursor(ctx context.Context, session, room string, line *model.Line, at time.Time) error
	// Cursors lists the rooms a session has read.
	Cursors(ctx context.Context, session string) ([]model.Cursor, error)
	// PostedRooms lists the rooms the session has said something in.
	PostedRooms(ctx context.Context, session string) ([]string, error)
	// CountUnread counts lines of the room after the cursor (all lines when
	// nil) that the session did not write itself, and returns the time of
	// the newest line of the room.
	CountUnread(ctx context.Context, room, session string, cur *model.Cursor) (int64, time.Time, error)
}

// Resolver says whether a room exists for the caller: the project or task
// behind it must exist in the tenant and be inside the caller's areas.
// It returns errx.NotFound otherwise, and nothing is then read or written.
type Resolver interface {
	Resolve(ctx context.Context, ref model.Ref) error
}

// PostInput is a line to say.
type PostInput struct {
	Room string
	Text string
	// Kind is say (default) or request.
	Kind string
	// Author is the display label; required.
	Author        string
	AuthorSession string
	Machine       string
}

// ReadInput selects the lines to read.
type ReadInput struct {
	Room string
	// Since is the id of a line: only lines after it are returned. Empty
	// returns the newest Limit lines.
	Since string
	// Session is the reader's session id; the caller has checked that it
	// exists. When set and Since is empty, the lines after the last one this
	// session read are returned, and the session's position moves to the
	// last line returned. An explicit Since does not move it.
	Session string
	// Limit defaults to DefaultLimit and is capped at MaxLimit.
	Limit int
}

// Read limits.
const (
	DefaultLimit = 50
	MaxLimit     = 200
)

// Service is the room log.
type Service interface {
	// Post adds a line to a room that exists for the caller.
	Post(ctx context.Context, in *PostInput) (*model.Line, error)
	// Read returns lines of a room that exists for the caller, oldest first.
	Read(ctx context.Context, in *ReadInput) ([]model.Line, error)
	// Unread lists the rooms where the session has unread lines: rooms it
	// read or said something in, and that are still visible to the caller.
	Unread(ctx context.Context, session string) ([]model.Unread, error)
	// Members lists the open sessions that listen to a room (see
	// model.MembershipWindow and model.Why for who counts).
	Members(ctx context.Context, name string) ([]model.Member, error)
	// Listens reports whether the session takes part in a room: it is a
	// member (see Members) or has said something there and did not leave.
	Listens(ctx context.Context, name, session string) (bool, error)
	// Join makes an existing session a member of a room that exists for the
	// caller; Leave removes it, also when its activity would keep it in.
	Join(ctx context.Context, name, session string) error
	Leave(ctx context.Context, name, session string) error
	// PostAsOwner says a request line as the owner and hands its full text to
	// every member; the delivery says how many got it. A failed delivery
	// does not fail the post: the line is stored.
	PostAsOwner(ctx context.Context, in *OwnerInput) (*model.Line, *model.Delivery, error)
	// RetryOwnerLine hands an owner line to the current members that do not
	// have it yet; the ones that have it are not sent it twice.
	RetryOwnerLine(ctx context.Context, name, lineID string) (*model.Delivery, error)
}
