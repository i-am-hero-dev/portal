// Package agentmsg is the agent session inbox (HERO-89): when the owner (or
// anyone other than the agent) comments on a task, adds a file or link,
// changes its status or takes the claim away, a message is queued for the
// agent that holds the task. Channels deliver it — MCP pull (my_messages),
// the Claude Code hook, later a local relay — and the agent acks it.
//
// Messages are addressed to the task, not to a token: after an MCP reconnect
// the agent has a new token but still works on the same task.
package agentmsg

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Message kinds. KindPause asks the agent to stop working on the task.
const (
	KindComment    = "comment"
	KindAttachment = "attachment"
	KindLink       = "link"
	KindStatus     = "status"
	KindPause      = "pause"
	// KindDirect is free text the owner (or the dispatcher) sent to one
	// session from the sessions page or send_session_message. It is
	// addressed to SessionID, not to a task, so it reaches a session that
	// holds no task.
	KindDirect = "direct"
	// KindReply is the session's answer to the owner (reply_to_owner). It
	// is stored on the same session feed, already acked, so it is shown on
	// the sessions page and never handed back to the session.
	KindReply = "reply"
	// KindOrchestrator is a message to the orchestrator of a project. It is keyed by ProjectID,
	// not by session, so it outlives the session; the next run of the orchestrator reads it.
	KindOrchestrator = "orchestrator"
)

// Reply limit: a session may post at most MaxReplies answers per
// ReplyWindow, so a looping agent cannot flood the owner's sessions page.
const (
	MaxReplies  = 30
	ReplyWindow = 10 * time.Minute
)

// MaxDirectText caps a direct message; longer text is refused, not cut,
// because a cut instruction can mean something else.
const MaxDirectText = 4000

// Outcomes a runner reports for a leased message.
const (
	// OutcomeDelivered: the write into the session succeeded (a socket
	// write or an accepted RPC; it does not prove the model read it).
	OutcomeDelivered = "delivered"
	// OutcomeFailed: nothing was sent; the message goes back to the queue.
	OutcomeFailed = "failed"
	// OutcomeUncertain: sent, but the result is unknown.
	OutcomeUncertain = "uncertain"
)

// ViaRunner is the delivery channel recorded for messages a runner wrote.
const ViaRunner = "runner"

// DirectTTL: a direct message not handed over within an hour expires. It
// is no longer leased or shown to the session (the session was gone, or
// its channel never took it), and get_session_message reports it expired,
// so the sender learns it should pick another session.
const DirectTTL = time.Hour

// Retention: a message lives 30 days, delivered or not.
const Retention = 30 * 24 * time.Hour

// MaxText caps the stored text; the message points at the task for the rest.
const MaxText = 500

// Message is one entry of the inbox.
type Message struct {
	ID       bson.ObjectID `bson:"_id,omitempty"`
	TenantID string        `bson:"tenantID"`
	TaskID   bson.ObjectID `bson:"taskID"`
	TaskKey  string        `bson:"taskKey"`
	// SessionID is set on direct messages (TaskID is then zero): the
	// Claude Code session the message is for.
	SessionID string `bson:"sessionID,omitempty"`
	// ProjectID is set on a message to an orchestrator only.
	ProjectID bson.ObjectID `bson:"projectID,omitempty"`
	// OwnerID is set with SessionID: the person whose session it is. Only
	// they read the message. A task message has none: the task is shared.
	OwnerID string `bson:"ownerID,omitempty"`
	// FromSession is set on a direct message one session sent to another
	// (send_session_message with from_session_id): the receiver's answer is
	// then also queued for that session, so two sessions can talk.
	FromSession string `bson:"fromSession,omitempty"`
	// IsAnswer marks a forwarded answer. An answer to an answer is not
	// forwarded again, so two agents that answer every message cannot loop;
	// a session continues a conversation with a new send_session_message.
	IsAnswer bool `bson:"isAnswer,omitempty"`
	// ReplyTo is, on a session's answer (the owner's copy and a forwarded
	// copy), the id of the message it answers, so the sender can look the
	// answer up by its own message id.
	ReplyTo string `bson:"replyTo,omitempty"`
	// Room is set on a room notification (a mention, a request, an owner
	// line): the room it is about, "HERO-12". Such a message has no
	// FromSession, so an answer to it stays with the owner, and notAnswerable
	// refuses to forward one even if a sender were ever added.
	Room string `bson:"room,omitempty"`
	// Steer marks a direct message whose sender asked for a steer
	// ("!steer " in front of the text). Kept apart from Text because a
	// session-to-session message gets a header in front of its text.
	Steer bool `bson:"steer,omitempty"`
	// ReplyID is the client-made idempotency key of a session's answer: the
	// relay retries a post whose response was lost, and a second post with
	// the same key for the same session returns this message instead of
	// storing another one. Empty on everything else.
	ReplyID string `bson:"replyID,omitempty"`
	Kind    string `bson:"kind"`
	Text    string `bson:"text"`
	// By is who made the change ("you", or an agent name).
	By string `bson:"by"`
	// HolderActorID / HolderName are the claim holder the message was meant
	// for when it was created (audit; delivery goes by task).
	HolderActorID string    `bson:"holderActorID"`
	HolderName    string    `bson:"holderName,omitempty"`
	CreatedAt     time.Time `bson:"createdAt"`
	// DeliveredAt / DeliveredVia: the first channel that handed it over.
	DeliveredAt  *time.Time `bson:"deliveredAt,omitempty"`
	DeliveredVia string     `bson:"deliveredVia,omitempty"`
	// AckAt: the agent confirmed it read the message; acked messages are
	// no longer pending.
	AckAt *time.Time `bson:"ackAt,omitempty"`
	// LeaseUntil / LeaseOwner: a runner reserved the message to write it
	// into a session. While the lease runs no other consumer gets it; the
	// owner is kept after settling so a repeated result is recognised.
	LeaseUntil *time.Time `bson:"leaseUntil,omitempty"`
	LeaseOwner string     `bson:"leaseOwner,omitempty"`
	// LeaseSession is the session the runner leased the message for (also
	// for task messages, which carry no SessionID): a read confirmation is
	// accepted only from that session.
	LeaseSession string `bson:"leaseSession,omitempty"`
	// SeenAt: the session's hook found the message in the transcript, i.e.
	// the model received it (written is not read: a socket write only
	// queues it in the session).
	SeenAt *time.Time `bson:"seenAt,omitempty"`
	// UncertainAt: the runner could not tell whether the write reached the
	// session (a timeout after sending). Such a message is never handed out
	// again on its own: a blind retry could run the same command twice.
	UncertainAt *time.Time `bson:"uncertainAt,omitempty"`
	// RecalledAt: the sender took the message back while a runner was writing it. When that
	// write fails, the message is not handed out again.
	RecalledAt *time.Time `bson:"recalledAt,omitempty"`
	// Barrier: no message, only its id, taken so that a late store of it fails.
	Barrier bool `bson:"barrier,omitempty"`
	// Settles: it carries the step to settle the text of a task. It is shown only while its
	// session has that step (task Assignment.MessageID is this message).
	Settles bool `bson:"settles,omitempty"`
	// Step: of a hand-out's message, which step and session it is a try of, see WithStep.
	Step     string    `bson:"step,omitempty" json:"-"`
	ExpireAt time.Time `bson:"expireAt"`
}

// NeverShown: it was taken back before its session could get it, so nobody answers it.
func (m *Message) NeverShown() bool {
	return m.RecalledAt != nil && m.DeliveredAt == nil && m.SeenAt == nil && m.UncertainAt == nil
}

// Line is the message as one sentence for an agent.
func (m *Message) Line() string {
	switch m.Kind {
	case KindPause:
		return m.TaskKey + ": STOP working on this task (" + m.Text + ") — " + m.By + ". Ask the owner before continuing."
	case KindStatus:
		return m.TaskKey + ": status " + m.Text + " — " + m.By
	case KindAttachment:
		return m.TaskKey + ": " + m.By + " attached " + m.Text
	case KindDirect:
		return m.By + " says: " + m.Text
	case KindLink:
		return m.TaskKey + ": " + m.By + " added a link " + m.Text
	}
	return m.TaskKey + ": " + m.By + " commented: " + m.Text
}
