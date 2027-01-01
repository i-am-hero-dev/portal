package agentmsg

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/agentevent/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// Storage persists messages. Tenant-scoped by ctx.
type Storage interface {
	Insert(ctx context.Context, m *Message) error
	// FindDirect finds an exact previous delivery of the given dispatch slot.
	FindDirect(ctx context.Context, id bson.ObjectID, sessionID, text, by string) (*Message, error)
	// Pending returns unacked messages of the tasks, oldest first.
	Pending(ctx context.Context, taskIDs []bson.ObjectID, limit int) ([]Message, error)
	// MarkDelivered sets deliveredAt/Via on messages not delivered yet.
	MarkDelivered(ctx context.Context, ids []bson.ObjectID, via string, at time.Time) error
	// Ack acks messages of the tasks (all pending ones when ids is empty).
	Ack(ctx context.Context, taskIDs, ids []bson.ObjectID, at time.Time) (int64, error)
	// PendingForSession returns unacked direct messages of a session,
	// oldest first.
	PendingForSession(ctx context.Context, sessionID string, limit int) ([]Message, error)
	// TakeDirect delivers and acks one pending direct message of a session and returns it as
	// it was taken. nil: a runner, another pull or its sender took it first.
	TakeDirect(ctx context.Context, sessionID string, id bson.ObjectID, via string, at time.Time) (*Message, error)
	// RecentForSession returns the newest direct messages of a session,
	// acked or not, newest first (the sessions page shows what was sent).
	RecentForSession(ctx context.Context, sessionID string, limit int) ([]Message, error)
	// RecentForSessions batches the newest messages for each selected session.
	RecentForSessions(ctx context.Context, sessionIDs []string, limit int) (map[string][]Message, error)
	// CountReplies counts the session's replies created at or after since.
	CountReplies(ctx context.Context, sessionID string, since time.Time) (int64, error)
	// FindMessage loads one message by id (errx.NotFound when missing).
	FindMessage(ctx context.Context, id bson.ObjectID) (*Message, error)
	// Recall takes back a direct message that nobody has: from its first write on no
	// runner and no pull can take it. False: somebody has it, or there is none. One that a
	// runner is writing right now counts as had, but is not handed out again when that fails.
	Recall(ctx context.Context, id bson.ObjectID, now time.Time) (bool, error)
	// Bar returns the message under id, whoever's it is. When there is none it first stores a
	// barrier: no message, so that a store of that id fails from then on.
	Bar(ctx context.Context, id bson.ObjectID, sessionID string, now time.Time) (*Message, error)
	// GiveBack undoes a take or a lease of a direct message that was not shown: m is as
	// that returned it. recalled: nobody gets it any more; else it waits for the next one.
	// Nothing changes when somebody else has it by now.
	GiveBack(ctx context.Context, m *Message, recalled bool, now time.Time) error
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
	// LeaseMany reserves pending messages for all queues, capped per scope.
	LeaseMany(ctx context.Context, scopes []LeaseScope, owner string, until, now time.Time, limit int) ([]Message, error)
	// Settle records the runner's outcome for one leased message; false
	// means the owner does not hold it (any more).
	Settle(ctx context.Context, owner string, id bson.ObjectID, outcome string, at time.Time) (bool, error)
	// DirectOf returns those of the ids that are direct messages to this session of the
	// caller's person, seen or not.
	DirectOf(ctx context.Context, sessionID string, ids []bson.ObjectID) ([]bson.ObjectID, error)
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
	// FindMCPSession finds the session whose MCP calls have this actor id
	// ("<token id>#<X-Iamhero-Session>"); the open one active last when several
	// had it, as after /clear.
	FindMCPSession(ctx context.Context, actorID string) (*eventmodel.Session, error)
}

// NoChannelError is the refusal for a session that cannot receive messages:
// the channel is the only delivery path, so without a live one the text
// would wait in the queue forever and the sender would think it was read.
func NoChannelError(sessionID string) error {
	return errx.Conflict("session " + sessionID + " has no iamhero channel: it cannot receive messages until it is restarted with the channel")
}

const maybeOpen = "It may be open or closed: iamhero does not know. The message was not sent; try again in a few minutes before you replace the session."

// SilentError is the refusal for a session that is not known to have ended but
// whose channel has been silent since seen (its last poll), or whose runner
// reported a problem (DeliveryProblem) a while ago. It must not
// read as "the session is gone": the runner may only be late, and a reader who
// believes the worst replaces a session that works.
func SilentError(sessionID, machine, problem string, seen *time.Time, now time.Time) error {
	if seen == nil {
		return NoChannelError(sessionID)
	}
	if problem != "" {
		return errx.Conflict("session " + sessionID + " cannot be reached: the last problem was: " + problem + ". " + maybeOpen)
	}
	if machine == "" {
		machine = "its computer"
	}
	return errx.Conflict(fmt.Sprintf("session %s cannot be reached: its channel on %s has been silent for %d min, since %s. "+maybeOpen,
		sessionID, machine, int(now.Sub(*seen).Minutes()), seen.UTC().Format(time.RFC3339)))
}

// UndeliverableError refuses a message to a session that is open but cannot
// be reached, with the runner's reason (model.Session.DeliveryProblem).
func UndeliverableError(sessionID, problem string) error {
	return errx.Conflict("session " + sessionID + " is open but cannot take messages: " + problem + ". The message was not sent.")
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

// Assignments keeps on a task that the session it was handed to has the message, and knows
// which steps still run (the task storage).
type Assignments interface {
	// Settling returns those of the messages whose session still has the step to settle the
	// text of a task that the message gave it.
	Settling(ctx context.Context, messageIDs []bson.ObjectID, now time.Time) ([]bson.ObjectID, error)
	MarkAssignmentsSeen(ctx context.Context, sessionID string, messageIDs []bson.ObjectID, at time.Time) error
}

// TaskIntervals lists the stretches of Claude Code sessions that worked on
// a task, oldest first (the agentevent interval storage). It is how a task
// finds the session that last worked on it after the claim is released:
// the session's own task binding is removed on release, intervals stay.
type TaskIntervals interface {
	IntervalsForTask(ctx context.Context, taskID bson.ObjectID) ([]eventmodel.Interval, error)
}
