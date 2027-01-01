package service

import (
	"context"
	"path"
	"strings"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
)

// Directory rules route hook events by the session's working directory, for
// folders that have no git remote (notes, scratch folders, run outputs).
// Like repos, a directory an API token asks for is only a proposal: it is
// stored as pending and routes nothing until the owner confirms it on the
// project page, because a wrong prefix such as /Users/me would pull every
// session of that computer into the project.

// AddDirectory adds a confirmed directory rule (the owner's own session) and
// back-fills its last 30 days of events.
func (s *RouteService) AddDirectory(ctx context.Context, projectID, dir string) (*model.Route, int, error) {
	return s.add(ctx, projectID, model.RouteCwdPrefix, dir, "")
}

// ProposeDirectory stores a directory an API token asked for as pending.
// Nothing uses it and no event is back-filled until the owner confirms it
// (ConfirmRepo confirms any pending rule, whatever its kind).
func (s *RouteService) ProposeDirectory(ctx context.Context, projectID, dir, proposedBy string) (*model.Route, error) {
	if proposedBy == "" {
		proposedBy = "an API token" // never empty: a non-empty value is what marks the rule pending
	}
	r, _, err := s.insertRoute(ctx, projectID, model.RouteCwdPrefix, dir, "", proposedBy)
	return r, err
}

// RemoveDirectory removes the directory rule with that path, pending or
// confirmed. The path is cleaned the same way as on insert, so a trailing
// slash still finds the rule.
func (s *RouteService) RemoveDirectory(ctx context.Context, projectID, dir string) error {
	list, err := s.ListRoutes(ctx, projectID)
	if err != nil {
		return err
	}
	want := path.Clean(strings.TrimSpace(dir))
	for i := range list.Routes {
		r := &list.Routes[i]
		if r.Kind == model.RouteCwdPrefix && r.Pattern == want {
			return s.cfg.Storage.DeleteRoute(ctx, r.ProjectID, r.ID)
		}
	}
	return agentevent.ErrRouteNotFound
}
