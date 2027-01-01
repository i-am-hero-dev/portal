package mcpserver

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.uber.org/zap"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

// checkRoleSession lets an orchestrator run hand a task only to a session that the
// settings of the project list for tasks. Without the settings nothing is handed
// out. Any other caller is not limited.
func (s *Server) checkRoleSession(ctx context.Context, t *taskmodel.Task, sessionID string) error {
	if !isOrchestrator(ctx) || sessionID == "" { // without an id nothing can be assigned
		return nil
	}
	if s.orchestrators == nil {
		return errRunScope("hand out a task: this server cannot read which sessions get tasks")
	}
	listed, err := s.orchestrators.TaskSessions(ctx, t.ProjectID)
	if err != nil {
		return fmt.Errorf("read which sessions get tasks: %w", err)
	}
	if slices.Contains(listed, sessionID) {
		return nil
	}
	msg := "session " + sessionID + " is not listed for tasks in the orchestrator settings of this project; nothing was assigned or sent. "
	if len(listed) == 0 {
		return errx.Forbidden(msg + "No session is listed for tasks. " + s.withNoSession(ctx, t, listed, sessionID))
	}
	free, err := s.freeListed(ctx, t, listed)
	switch {
	case err != nil:
		logctx.L(ctx, s.cfg.Logger).Warn("free sessions for a refused assignment", zap.String("task", t.Key), zap.Error(err))
		return errx.Forbidden(msg + "Listed sessions: " + strings.Join(listed, "; ") + ".")
	case free == "":
		return errx.Forbidden(msg + "No listed session is free now. Listed sessions: " + strings.Join(listed, "; ") + ".")
	}
	return errx.Forbidden(msg + "Listed sessions that are free: " + free + ".")
}

// freeListed names the listed sessions that are free and not silent, "" for none.
func (s *Server) freeListed(ctx context.Context, t *taskmodel.Task, listed []string) (string, error) {
	free, err := s.orchestrators.FreeSessions(ctx, t.ProjectID, listed)
	if err != nil || len(free) == 0 {
		return "", err
	}
	ids := make([]string, 0, len(free))
	for _, o := range free {
		ids = append(ids, o.ID)
	}
	silent, err := s.orchestrators.SilentOf(ctx, ids) // one lookup for all candidates
	if err != nil {
		return "", err
	}
	names := make([]string, 0, len(free))
	for _, o := range free {
		if silent[o.ID] == nil {
			names = append(names, fmt.Sprintf("%s %q", o.ID, o.Name))
		}
	}
	return strings.Join(names, "; "), nil
}

// checkSilentSession refuses a run a session that would not read the task: its last
// assignment ran into silence, or its turn hangs. Anybody else decides for themself.
func (s *Server) checkSilentSession(ctx context.Context, t *taskmodel.Task, sessionID string) error {
	if !isOrchestrator(ctx) || sessionID == "" || s.orchestrators == nil {
		return nil
	}
	silent, err := s.orchestrators.Silent(ctx, sessionID)
	if err != nil {
		return fmt.Errorf("read whether the session is silent: %w", err)
	}
	if silent == nil {
		return nil
	}
	why := "its turn has not ended"
	if silent.TaskKey != "" {
		why = silent.TaskKey + " ended as silent there"
	}
	msg := fmt.Sprintf("session %s has shown no activity since %s and %s; nothing was assigned or sent. It gets a task again after it shows activity. ",
		sessionID, silent.Since.UTC().Format(time.RFC3339), why)
	listed, err := s.orchestrators.TaskSessions(ctx, t.ProjectID)
	if err != nil {
		return fmt.Errorf("read which sessions get tasks: %w", err)
	}
	free, err := s.freeListed(ctx, t, listed)
	switch {
	case err != nil:
		logctx.L(ctx, s.cfg.Logger).Warn("free sessions for a refused assignment", zap.String("task", t.Key), zap.Error(err))
	case free == "":
		return errx.Conflict(msg + "No listed session is free now.")
	default:
		msg += "Listed sessions that are free: " + free + "."
	}
	return errx.Conflict(strings.TrimSpace(msg))
}
