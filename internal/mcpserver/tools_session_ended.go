// Package mcpserver — tools_session_ended.go refuses a message to a session
// that has ended or cannot be reached, and names the open sessions to send it to instead.
package mcpserver

import (
	"context"
	"fmt"
	"strings"

	"go.uber.org/zap"

	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/utc"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentmsg"
)

// maxAlternatives caps the open sessions offered instead of an ended one.
const maxAlternatives = 5

// endedWarning says, before a message is queued for sessionID, whether that
// session has ended (SessionEnd), is open but the runner cannot reach it, or was
// not heard from for minutes, and lists open sessions on the same machine
// in the same folder or with the same name. The send is then refused with
// that text: a message to an ended session waited unread until it expired,
// while the sender believed it was on its way. A failed session lookup only
// drops the check (logged).
func (s *Server) endedWarning(ctx context.Context, sessionID string) string {
	if s.cfg.Sessions == nil {
		return ""
	}
	rows, err := s.cfg.Sessions.ListSessions(ctx)
	if err != nil {
		logctx.L(ctx, s.cfg.Logger).Debug("ended-session check skipped", zap.Error(err))
		return ""
	}
	target := s.findTarget(ctx, rows, sessionID)
	now := utc.Now()
	if target == nil || target.HasLiveChannel(now) {
		return ""
	}
	names := make([]string, 0, maxAlternatives)
	var open []string
	for i := range rows {
		r := &rows[i]
		if !r.HasLiveChannel(now) || r.SessionID == sessionID || r.Machine != target.Machine {
			continue
		}
		if !sameNonEmpty(r.Cwd, target.Cwd) && !sameNonEmpty(r.DisplayName(), target.DisplayName()) {
			continue
		}
		if len(open) == maxAlternatives {
			break
		}
		open = append(open, r.SessionID)
		names = append(names, fmt.Sprintf("%s %q", r.SessionID, r.DisplayName()))
	}
	warning := fmt.Sprintf("session %s ended", sessionID)
	if at := rfc3339(target.EndedAt); target.Closed && at != "" {
		warning += " at " + at
	}
	warning += "; nobody would read the message, so it was not sent."
	if !target.Closed {
		warning = agentmsg.SilentError(sessionID, target.Machine, target.DeliveryProblem, target.ChannelSeenAt, now).Error()
	}
	if why := target.Undeliverable(now); why != "" {
		warning = agentmsg.UndeliverableError(sessionID, why).Error()
	}
	if len(open) == 0 {
		return warning + " No open session on that machine has the same folder or name."
	}
	warning += " Open sessions with the same folder or name: " + strings.Join(names, "; ") + "."
	if target.Closed {
		warning += " Send it to one of them instead."
	}
	return warning
}

// sameNonEmpty is a == b where an empty value matches nothing: two sessions
// without a folder (or a name) have nothing in common, and offering one for
// the other would send the message to an unrelated session.
func sameNonEmpty(a, b string) bool {
	return a != "" && a == b
}

// findTarget is the target's row from the list, or, for a session older
// than the list's week, its own lookup, so it gets alternatives too. nil
// when it is unknown (the send then reports that itself).
func (s *Server) findTarget(ctx context.Context, rows []model.SessionRow, sessionID string) *model.SessionRow {
	for i := range rows {
		if rows[i].SessionID == sessionID {
			return &rows[i]
		}
	}
	r, err := s.cfg.Sessions.GetSession(ctx, sessionID)
	if err != nil {
		return nil
	}
	return r
}

func machineName(m string) string {
	if m == "" {
		return "its machine"
	}
	return m
}
