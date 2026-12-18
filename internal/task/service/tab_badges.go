package service

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// The task page tabs that carry a badge.
const (
	TabComments = "comments"
	TabRoom     = "room"
)

// TabSeenStore keeps when the owner last looked at a tab of a task page.
type TabSeenStore interface {
	SeenAt(ctx context.Context, taskID bson.ObjectID, tab string) (time.Time, error)
	MarkSeen(ctx context.Context, taskID bson.ObjectID, tab string, at time.Time) error
}

// CommentLister lists the comments of a task (the comment service).
type CommentLister interface {
	ListByTask(ctx context.Context, taskID string) ([]*model.Comment, error)
}

// RoomCounter counts the lines of a room written by others than the owner
// after a time. It is the room service behind an adapter, so the task
// domain does not import the room domain.
type RoomCounter interface {
	NewLines(ctx context.Context, room string, since time.Time) (int, error)
}

// TabBadges counts what is new on the comments and room tabs of a task page
// since the owner last looked at each, so a tab that is not open can say
// "3 new". The owner's own comments and lines never count: they are not
// news to the owner.
type TabBadges struct {
	seen     TabSeenStore
	comments CommentLister
	rooms    RoomCounter // nil: no room count
	clock    func() time.Time
}

// NewTabBadges creates the counter; rooms may be nil (no room tab count).
func NewTabBadges(seen TabSeenStore, comments CommentLister, rooms RoomCounter) (*TabBadges, error) {
	if seen == nil || comments == nil {
		return nil, errors.New("tab badges: seen store and comments are required")
	}
	return &TabBadges{seen: seen, comments: comments, rooms: rooms, clock: utc.Now}, nil
}

// SetClock replaces the clock in tests.
func (b *TabBadges) SetClock(now func() time.Time) { b.clock = now }

// Badges marks the open tab as seen now (when mark is set) and returns the
// new-item count of each other badge tab (a tab with nothing new is left
// out). mark is off while the open tab's content may not be on screen yet:
// a room log that fails to load must not clear the owner's unread lines.
// The caller has loaded the task, so taskID and taskKey are the caller's to
// see.
func (b *TabBadges) Badges(ctx context.Context, taskID, taskKey, active string, mark bool) (map[string]int, error) {
	id, err := bson.ObjectIDFromHex(taskID)
	if err != nil {
		return nil, errx.Validation("task id is not valid")
	}
	now := b.clock()
	if mark && (active == TabComments || active == TabRoom) {
		if err := b.seen.MarkSeen(ctx, id, active, now); err != nil {
			return nil, err
		}
	}
	out := map[string]int{}
	if active != TabComments {
		n, err := b.newComments(ctx, id, taskID)
		if err != nil {
			return nil, err
		}
		if n > 0 {
			out[TabComments] = n
		}
	}
	if active != TabRoom && b.rooms != nil {
		since, err := b.seen.SeenAt(ctx, id, TabRoom)
		if err != nil {
			return nil, err
		}
		n, err := b.rooms.NewLines(ctx, taskKey, since)
		if err != nil {
			return nil, err
		}
		if n > 0 {
			out[TabRoom] = n
		}
	}
	return out, nil
}

// newComments counts the comments not written by a user (the owner) after
// the comments tab was last seen. Comments with no author type are old
// user comments.
func (b *TabBadges) newComments(ctx context.Context, id bson.ObjectID, taskID string) (int, error) {
	since, err := b.seen.SeenAt(ctx, id, TabComments)
	if err != nil {
		return 0, err
	}
	cs, err := b.comments.ListByTask(ctx, taskID)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, c := range cs {
		if c.AuthorType == "" || c.AuthorType == string(actor.TypeUser) {
			continue
		}
		if c.CreatedAt.After(since) {
			n++
		}
	}
	return n, nil
}
