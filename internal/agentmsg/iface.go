package agentmsg

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/agentevent/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// Storage persists messages. Tenant-scoped by ctx.
type Storage interface {
	Insert(ctx context.Context, m *Message) error
	// Pending returns unacked messages of the tasks, oldest first.
	Pending(ctx context.Context, taskIDs []bson.ObjectID, limit int) ([]Message, error)
	// MarkDelivered sets deliveredAt/Via on messages not delivered yet.
	MarkDelivered(ctx context.Context, ids []bson.ObjectID, via string, at time.Time) error
	// Ack acks messages of the tasks (all pending ones when ids is empty).
	Ack(ctx context.Context, taskIDs, ids []bson.ObjectID, at time.Time) (int64, error)
	// PendingForSession returns unacked direct messages of a session,
	// oldest first.
	PendingForSession(ctx context.Context, sessionID string, limit int) ([]Message, error)
	// AckSession acks the given direct messages of a session.
	AckSession(ctx context.Context, sessionID string, ids []bson.ObjectID, at time.Time) (int64, error)
	// RecentForSession returns the newest direct messages of a session,
	// acked or not, newest first (the sessions page shows what was sent).
	RecentForSession(ctx context.Context, sessionID string, limit int) ([]Message, error)
	// CountReplies counts the session's replies created at or after since.
	CountReplies(ctx context.Context, sessionID string, since time.Time) (int64, error)
	// FindMessage loads one message by id (errx.NotFound when missing).
	FindMessage(ctx context.Context, id bson.ObjectID) (*Message, error)
	// CountForwards counts answers forwarded from fromSession to toSession
	// created at or after since.
	CountForwards(ctx context.Context, toSession, fromSession string, since time.Time) (int64, error)
	// AnswersTo returns the session answers tied to one message, oldest first.
	AnswersTo(ctx context.Context, messageID string, limit int) ([]Message, error)
	// LinkReply ties a stored answer to the message it answers.
	LinkReply(ctx context.Context, id bson.ObjectID, replyTo string) error
	// FindByReplyID loads the answer a session stored under a client-made
	// reply id (errx.NotFound when there is none).
	FindByReplyID(ctx context.Context, sessionID, replyID string) (*Message, error)
	// Lease reserves pending messages of the scope for a runner.
	Lease(ctx context.Context, scope LeaseScope, owner string, until, now time.Time, limit int) ([]Message, error)
	// Settle records the runner's outcome for one leased message; false
	// means the owner does not hold it (any more).
	Settle(ctx context.Context, owner string, id bson.ObjectID, outcome string, at time.Time) (bool, error)
	// MarkSeen records that the session received the messages; only
	// messages addressed to it (direct, or leased for it) change.
	MarkSeen(ctx context.Context, sessionID string, ids []bson.ObjectID, at time.Time) (int64, error)
}

// LeaseScope says which queue a lease reads: the direct messages of one
// session, or the messages of one task. Exactly one field is set.
type LeaseScope struct {
	SessionID string
	TaskID    bson.ObjectID
	// For is the session the messages are leased for (set for both kinds).
	For string
}

// SessionFinder loads the session a message is addressed to (in the caller's
// tenant) to check that it exists and has a live channel before a message is
// queued for it. It returns agentevent.ErrSessionNotFound for an unknown id.
type SessionFinder interface {
	FindSession(ctx context.Context, sessionID string) (*eventmodel.Session, error)
}

// NoChannelError is the refusal for a session that cannot receive messages:
// the channel is the only delivery path, so without a live one the text
// would wait in the queue forever and the sender would think it was read.
func NoChannelError(sessionID string) error {
	return errx.Conflict("session " + sessionID + " has no iamhero channel: it cannot receive messages until it is restarted with the channel")
}

// TaskReader loads tasks in the request's tenant and area scope (the task
// storage; it applies the token's areas, so a Work token never reads a Home
// task's messages).
type TaskReader interface {
	FindByID(ctx context.Context, id bson.ObjectID) (*taskmodel.Task, error)
	FindByKey(ctx context.Context, key string) (*taskmodel.Task, error)
	// ClaimedBy lists the tasks the actor holds an active claim on.
	ClaimedBy(ctx context.Context, actorID string, now time.Time) ([]*taskmodel.Task, error)
}

// TaskIntervals lists the stretches of Claude Code sessions that worked on
// a task, oldest first (the agentevent interval storage). It is how a task
// finds the session that last worked on it after the claim is released:
// the session's own task binding is removed on release, intervals stay.
type TaskIntervals interface {
	IntervalsForTask(ctx context.Context, taskID bson.ObjectID) ([]eventmodel.Interval, error)
}
