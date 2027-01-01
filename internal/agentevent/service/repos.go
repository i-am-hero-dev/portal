package service

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/errx"
)

// A project's repos are its git remote routing rules (HERO-90): one source
// of truth for "which repos belong to this project", used by the hook
// routing now and by PRs / the GitHub app later. A project may have any
// number of them (not always a monorepo); directory rules stay separate.

// AddRepo adds a repo (git remote rule) with an optional label and
// back-fills its last 30 days of events.
func (s *RouteService) AddRepo(ctx context.Context, projectID, remote, label string) (*model.Route, int, error) {
	return s.add(ctx, projectID, model.RouteGitRemote, remote, label)
}

// RemoveRepo removes the repo whose remote matches (any URL form).
func (s *RouteService) RemoveRepo(ctx context.Context, projectID, remote string) error {
	list, err := s.ListRoutes(ctx, projectID)
	if err != nil {
		return err
	}
	want := model.NormalizeRemote(remote)
	for i := range list.Routes {
		r := &list.Routes[i]
		if r.Kind == model.RouteGitRemote && r.Pattern == want {
			return s.removeRule(ctx, r)
		}
	}
	return agentevent.ErrRouteNotFound
}

// ProposeRepo stores a repo an API token asked for as pending (HERO-271).
// Nothing uses it and no event is back-filled until the owner confirms.
func (s *RouteService) ProposeRepo(ctx context.Context, projectID, remote, label, proposedBy string) (*model.Route, error) {
	if proposedBy == "" {
		proposedBy = "an API token" // never empty: a non-empty value is what marks the repo pending
	}
	r, _, err := s.insertRoute(ctx, projectID, model.RouteGitRemote, remote, label, proposedBy)
	return r, err
}

// ConfirmRepo is the owner's yes: the repo becomes the project's, and its
// last 30 days of events are linked like for a repo the owner added.
func (s *RouteService) ConfirmRepo(ctx context.Context, projectID, routeID string) (*model.Route, int, error) {
	p, err := s.project(ctx, projectID)
	if err != nil {
		return nil, 0, err
	}
	rid, err := bson.ObjectIDFromHex(routeID)
	if err != nil {
		return nil, 0, errx.Validation("invalid rule id")
	}
	r, err := s.cfg.Storage.ConfirmRoute(ctx, p.ID, rid)
	if err != nil {
		return nil, 0, err
	}
	defer s.noteRulesChange(ctx, p.ID)
	s.noteRepoChange(ctx, p.ID)
	n, err := s.backfill(ctx, r)
	if err != nil {
		return r, 0, fmt.Errorf("repo confirmed, back-fill failed: %w", err)
	}
	return r, n, nil
}

// RejectRepo is the owner's no: a pending repo is deleted. A confirmed rule
// is not touched (it has its own delete).
func (s *RouteService) RejectRepo(ctx context.Context, projectID, routeID string) error {
	list, err := s.ListRoutes(ctx, projectID)
	if err != nil {
		return err
	}
	for i := range list.Routes {
		if r := &list.Routes[i]; r.ID.Hex() == routeID && r.IsPending() {
			if err := s.cfg.Storage.DeleteRoute(ctx, r.ProjectID, r.ID); err != nil {
				return err
			}
			s.noteRulesChange(ctx, r.ProjectID)
			return nil
		}
	}
	return agentevent.ErrRouteNotFound
}
