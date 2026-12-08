package service

import (
	"context"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
)

var _ agentevent.ProjectSessions = (*RouteService)(nil)

// ListProjectSessions returns the sessions whose events the project's rules
// caught in the last 30 days (unlinked events are gone after that).
func (s *RouteService) ListProjectSessions(ctx context.Context, projectID string) ([]model.ProjectSession, error) {
	p, err := s.project(ctx, projectID)
	if err != nil {
		return nil, err
	}
	return s.cfg.Sessions.ProjectSessions(ctx, p.ID, s.nowFn().Add(-agentevent.BackfillWindow), agentevent.MaxProjectSessions)
}
