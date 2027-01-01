// Package endcause says what became of the message of an ended assignment, and so whether
// the task may be handed out again.
package endcause

import (
	"time"

	"iamhero.dev/internal/agentmsg"
	taskmodel "iamhero.dev/internal/task/model"
)

// What became of the message of an ended assignment.
const (
	Recalled       = "recalled"
	Seen           = "seen"
	Uncertain      = "uncertain"
	Delivered      = "delivered"
	Pending        = "pending"
	Suppressed     = "suppressed"
	SessionEnded   = "session_ended"
	NeverDelivered = "never_delivered"
)

// Of classifies the message of an end at now; msg is nil when there is none. The
// first fit counts. until is set for pending: the message cannot arrive after it.
func Of(end *taskmodel.AssignmentEnd, msg *agentmsg.Message, sessionEnded bool, now time.Time) (cause string, until time.Time) {
	leased := msg != nil && msg.LeaseUntil != nil && msg.LeaseUntil.After(now) && msg.DeliveredAt == nil && msg.UncertainAt == nil
	switch {
	case end.Recalled:
		return Recalled, time.Time{}
	case end.SeenAt != nil || msg != nil && msg.SeenAt != nil:
		return Seen, time.Time{}
	case msg != nil && msg.UncertainAt != nil:
		return Uncertain, time.Time{}
	case msg != nil && msg.DeliveredAt != nil:
		return Delivered, time.Time{}
	case leased:
		return Pending, *msg.LeaseUntil
	case msg != nil && msg.RecalledAt == nil && end.Settle == nil && msg.CreatedAt.Add(agentmsg.DirectTTL).After(now):
		return Pending, msg.CreatedAt.Add(agentmsg.DirectTTL)
	// A message of a text step that nobody got is shown to nobody once the step ended, and
	// taking it marks it as recalled: that is the guard of the step, not a recall.
	case end.Settle != nil:
		return Suppressed, time.Time{}
	case msg != nil && msg.RecalledAt != nil:
		return Recalled, time.Time{}
	case sessionEnded:
		return SessionEnded, time.Time{}
	}
	return NeverDelivered, time.Time{}
}
