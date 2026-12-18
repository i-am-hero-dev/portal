package service

import (
	"context"
	"time"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// routeAnswer sends the owner's answer to a question as a direct message.
//
// Order of targets: the session that asked, else the session of the active
// claim holder, else the task's last session (toLastSession). Each must have
// a live channel; the first one that has gets the text, so the agent never
// reads it twice. Nothing is queued when no target is reachable: the answer
// stays on the task. A holder whose session is not live does not stop the
// search (a stale claim must not swallow the answer), and a holder is never
// sent a task message, which would wait in the queue with nobody reading.
func (s *Service) routeAnswer(ctx context.Context, t *taskmodel.Task, c task.Change, now time.Time) {
	if s.toAskingSession(ctx, t, c, now) {
		return
	}
	if sid := claimSession(t, now); sid != "" && sid != c.SessionID && s.cfg.Sessions != nil &&
		s.directTo(ctx, t, sid, clip(c.Text, textLimit(c.Kind)), "the owner", now) {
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
	return s.directTo(ctx, t, c.SessionID, clip(c.Text, textLimit(c.Kind)), "the owner", now)
}

// textLimit is how many runes of a change's text a message keeps: an answer
// is a decision the agent needs whole, the other changes are a pointer to
// the task.
func textLimit(kind string) int {
	if kind == task.ChangeAnswer {
		return agentmsg.MaxDirectText
	}
	return agentmsg.MaxText
}
