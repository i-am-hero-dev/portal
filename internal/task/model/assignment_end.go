package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// How an assignment ended.
const (
	EndClaimed     = "claimed"
	EndTextSettled = "text_settled"
	EndRefused     = "refused"
	EndDeclined    = "declined"
	EndSilent      = "silent"
	EndWithdrawn   = "withdrawn"
	EndExpired     = "expired"
)

// EndListedFor is how long work_in_flight lists an ended assignment.
const EndListedFor = 24 * time.Hour

// AssignmentEnd is the newest ended assignment of a task. An expired or refused
// one holds the task while its message can arrive, see task.MessageHold.
type AssignmentEnd struct {
	ID          bson.ObjectID  `bson:"id"`
	SessionID   string         `bson:"sessionID"`
	SessionName string         `bson:"sessionName,omitempty"`
	MessageID   string         `bson:"messageID,omitempty"`
	Settle      *bson.ObjectID `bson:"settle,omitempty"`
	AssignedAt  time.Time      `bson:"assignedAt"`
	SeenAt      *time.Time     `bson:"seenAt,omitempty"`
	EndedAt     time.Time      `bson:"endedAt"`
	How         string         `bson:"how"`
	// Comment is what the session wrote on the task before it refused.
	Comment *bson.ObjectID `bson:"comment,omitempty"`
	// Recalled: iamhero took the message back before anybody got it.
	Recalled bool `bson:"recalled,omitempty"`
}

// NewestEnd is the newest ended assignment at now, nil when none is known. One that ran out
// stays where it is until a later write, and is read as expired.
func (t *Task) NewestEnd(now time.Time) *AssignmentEnd {
	a := t.Assignment
	if a == nil || a.ActiveAt(now) {
		return t.LastAssignmentEnd
	}
	return &AssignmentEnd{
		ID: a.ID, SessionID: a.SessionID, SessionName: a.SessionName, MessageID: a.MessageID, Settle: a.Settle,
		AssignedAt: a.AssignedAt, SeenAt: a.SeenAt, EndedAt: a.ExpiresAt, How: EndExpired, Recalled: a.Recalled,
	}
}
