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
)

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
	Kind     string        `bson:"kind"`
	Text     string        `bson:"text"`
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
	AckAt    *time.Time `bson:"ackAt,omitempty"`
	ExpireAt time.Time  `bson:"expireAt"`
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
	case KindLink:
		return m.TaskKey + ": " + m.By + " added a link " + m.Text
	}
	return m.TaskKey + ": " + m.By + " commented: " + m.Text
}
