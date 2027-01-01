package service

import (
	"context"

	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/logctx"
)

// RouteLister reads the rules that say which folder or repo is which project.
type RouteLister interface {
	ListRoutes(ctx context.Context) ([]model.Route, error)
}

// WithProjects makes the list say which project each session works in.
func (l *SessionList) WithProjects(r RouteLister, log *zap.Logger) *SessionList {
	l.routes, l.log = r, log
	return l
}

// readRoutes reads the rules once for all rows; nil when they are not known.
func (l *SessionList) readRoutes(ctx context.Context) *[]model.Route {
	if l.routes == nil {
		return nil
	}
	routes, err := l.routes.ListRoutes(ctx)
	if ctx.Err() != nil {
		return nil // the sessions could not be read, so nobody needs the rules
	}
	if err != nil {
		logctx.L(ctx, l.log).Warn("sessions list: read project rules", zap.Error(err))
		return nil
	}
	return &routes
}

// addProjects fills the projects of the rows. When the rules could not be read it is
// not called and the rows say so (ProjectsKnown stays false): the page still shows
// the sessions, and a send that depends on it is refused.
func addProjects(rows []model.SessionRow, routes []model.Route) {
	for i := range rows {
		rows[i].Projects, rows[i].ProjectsKnown = model.ProjectsOf(routes, &rows[i].Session), true
	}
}
