package mcpserver

import (
	"context"
	"strings"
	"time"

	"go.uber.org/zap"

	eventmodel "iamhero.dev/internal/agentevent/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// maxSessionIDLen bounds a session id, as reply_to_owner does (Claude Code
// uses UUIDs).
const maxSessionIDLen = 200

// SessionBinder keeps the task intervals of sessions: the same records the
// hook writes when it sees a claim_task. It is the agentevent interval
// storage.
type SessionBinder interface {
	BindInterval(ctx context.Context, sessionID string, b eventmodel.Binding, at time.Time) error
	CloseIntervals(ctx context.Context, sessionID string, at time.Time) error
}

// cleanSessionID trims an optional session_id and refuses an oversized one.
// Empty is fine: the id is optional.
func cleanSessionID(id string) (string, error) {
	id = strings.TrimSpace(id)
	if len(id) > maxSessionIDLen {
		return "", errx.Validation("session_id is longer than 200 characters")
	}
	return id, nil
}

// bindSession links the session to the claimed task. A session reaches a
// task through the hook's events; when the hook is silent (stale plugin,
// not installed) claim_task with session_id is the only way iamhero learns
// which session took the task, and without that link the owner's comments
// after release have nobody to go to. A failure is logged and does not
// fail the claim, which is already stored.
func (s *Server) bindSession(ctx context.Context, sessionID string, t *taskmodel.Task) {
	if sessionID == "" || s.cfg.SessionBinder == nil {
		return
	}
	b := eventmodel.Binding{TaskID: t.ID, TaskKey: t.Key}
	if err := s.cfg.SessionBinder.BindInterval(ctx, sessionID, b, utc.Now()); err != nil {
		s.cfg.Logger.Warn("claim: link session", zap.String("task", t.Key), zap.Error(err))
	}
}

// unbindSession ends the session's open task intervals after release_task,
// as the hook does on a release. The interval stays as history: the last
// session of a task is found from it.
func (s *Server) unbindSession(ctx context.Context, sessionID string, t *taskmodel.Task) {
	if sessionID == "" || s.cfg.SessionBinder == nil {
		return
	}
	if err := s.cfg.SessionBinder.CloseIntervals(ctx, sessionID, utc.Now()); err != nil {
		s.cfg.Logger.Warn("release: unlink session", zap.String("task", t.Key), zap.Error(err))
	}
}
