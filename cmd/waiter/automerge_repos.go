package main

import (
	"context"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	agentmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/runner/tags"
)

// Repos are the project's confirmed git remote rules (a pending repo never
// qualifies for auto-merge, HERO-271) as lowercase owner/name.
func (s autoMergeSettings) Repos(ctx context.Context, projectID bson.ObjectID) ([]string, error) {
	all, err := s.routes.ListRoutes(ctx)
	if err != nil {
		return nil, err
	}
	var out []string
	for i := range all {
		if all[i].ProjectID == projectID && all[i].Kind == agentmodel.RouteGitRemote && !all[i].IsPending() {
			out = append(out, strings.ToLower(tags.RepoName(all[i].Pattern)))
		}
	}
	return out, nil
}
