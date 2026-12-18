// Package mcpserver — tools_session_ended.go warns a sender whose message
// went to a session that has ended.
package mcpserver

import (
	"context"
	"fmt"
	"strings"

	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent/model"
)

// maxAlternatives caps the open sessions offered instead of an ended one.
const maxAlternatives = 5

// endedWarning says, for a message just queued for sessionID, whether that
// session has ended (SessionEnd), and lists open sessions on the same
// machine in the same folder or with the same name, so the sender can send
// it again where someone reads it. The message itself stays queued: an ended
// session can be resumed under the same id and then gets it. A failed
// session lookup only drops the warning (logged): the message is queued
// either way.
func (s *Server) endedWarning(ctx context.Context, sessionID string) (warning string, open []string) {
	if s.cfg.Sessions == nil {
		return "", nil
	}
	rows, err := s.cfg.Sessions.ListSessions(ctx)
	if err != nil {
		s.cfg.Logger.Debug("ended-session check skipped", zap.Error(err))
		return "", nil
	}
	var target *model.SessionRow
	for i := range rows {
		if rows[i].SessionID == sessionID {
			target = &rows[i]
			break
		}
	}
	if target == nil || !target.Closed {
		return "", nil
	}
	names := make([]string, 0, maxAlternatives)
	for i := range rows {
		r := &rows[i]
		if r.Closed || r.SessionID == sessionID || r.Machine != target.Machine {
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
	warning = fmt.Sprintf("session %s ended", sessionID)
	if at := rfc3339(target.EndedAt); at != "" {
		warning += " at " + at
	}
	warning += "; the message waits until it is resumed and nobody reads it before that."
	if len(open) == 0 {
		return warning + " No open session on that machine has the same folder or name.", nil
	}
	return warning + " Open sessions with the same folder or name: " + strings.Join(names, "; ") + ". Send it to one of them instead.", open
}

// sameNonEmpty is a == b where an empty value matches nothing: two sessions
// without a folder (or a name) have nothing in common, and offering one for
// the other would send the message to an unrelated session.
func sameNonEmpty(a, b string) bool {
	return a != "" && a == b
}
