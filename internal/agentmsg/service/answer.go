package service

import (
	"context"
	"time"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// routeAnswer sends the owner's answer to a question, or the reason a question
// came back, as a direct message.
//
// Order of targets: the session that asked, else the session of the active
// claim holder, else the task's last session (toLastSession). Each must have
// a live channel; the first one that has gets the text, so the agent never
// reads it twice. Nothing is queued when no target is reachable: the answer
// stays on the task. A holder whose session is not live does not stop the
// search (a stale claim must not swallow the answer), and a holder of the same
// person is never sent a task message, which would wait in the queue with
// nobody reading.
func (s *Service) routeAnswer(ctx context.Context, t *taskmodel.Task, c task.Change, now time.Time) {
	if s.toAskingSession(ctx, t, c, now) {
		return
	}
	if sid := s.holderSession(ctx, t, now); sid != "" && sid != c.SessionID &&
		s.directTo(ctx, t, sid, clip(c.Text, textLimit(c.Kind)), byName(actor.FromContext(ctx, tenant.Get(ctx))), now) {
		return
	}
	// Another member's agent holds the task: its session is not addressed from
	// here, but the task it holds is shared.
	if t.Claim.ActiveAt(now) && !t.Claim.HeldFor(actor.OwnerOr(ctx, tenant.Get(ctx)), tenant.Get(ctx)) {
		s.toHolder(ctx, t, c, t.Claim, now)
		return
	}
	s.toLastSession(ctx, t, c, now)
}

// toAskingSession sends the answer to the session that asked the question
// and reports whether it did.
//
// The text may list several answers; it is cut to the direct-message limit
// rather than the shorter limit of task messages, because an answer is a
// decision the agent needs whole.
func (s *Service) toAskingSession(ctx context.Context, t *taskmodel.Task, c task.Change, now time.Time) bool {
	if c.SessionID == "" || s.cfg.Sessions == nil {
		return false
	}
	return s.directTo(ctx, t, c.SessionID, clip(c.Text, textLimit(c.Kind)), byName(actor.FromContext(ctx, tenant.Get(ctx))), now)
}

// textLimit is how many runes of a change's text a message keeps: an answer
// is a decision the agent needs whole, the other changes are a pointer to
// the task.
func textLimit(kind string) int {
	if kind == task.ChangeAnswer || kind == task.ChangeReturned {
		return agentmsg.MaxDirectText
	}
	return agentmsg.MaxText
}
