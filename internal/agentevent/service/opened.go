package service

import (
	"context"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/sessionrelay"
	"iamhero.dev/pkg/logctx"
)

// OnOpened sets what runs after the first event of a session that a person has
// opened in the folder of a project. It runs once for a session, also when
// several of its first events arrive at the same moment; when it did not end well, again.
func (s *Service) OnOpened(f func(ctx context.Context, projectID bson.ObjectID, sessionID string) error) {
	s.opened = f
}

// tellOpened: a failure does not refuse the event, which is stored by now. A later
// event of the session asks again.
func (s *Service) tellOpened(ctx context.Context, projectID bson.ObjectID, h *model.Hook, now time.Time) {
	if s.opened == nil || !byPerson(h) {
		return
	}
	first, err := s.cfg.Storage.MarkOpened(ctx, h.SessionID, projectID, now)
	if err == nil && first {
		if err = s.opened(ctx, projectID, h.SessionID); err == nil {
			err = s.cfg.Storage.OpenedDone(ctx, h.SessionID)
		}
	}
	if err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("nobody was told of a new session", zap.String("session", h.SessionID), zap.String("project_id", projectID.Hex()), zap.Error(err))
	}
}

// byPerson: the runner reports the open Codex sessions only. Any other program
// says where it runs, and one without a terminal was started by a script or a
// runner: nobody could hand it a task.
func byPerson(h *model.Hook) bool {
	return strings.HasPrefix(h.SessionID, sessionrelay.CodexPrefix) || h.Process != nil && h.Process.TTY != ""
}
