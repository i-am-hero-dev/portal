package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/model"
)

// RoutesByRemote returns the git_remote rules of every tenant for one repo
// (pattern as NormalizeRemote gives it). It is the only cross-tenant read
// of rules: GitHub App deliveries (HERO-99) carry no tenant, the repo is
// what says whose projects they belong to. Callers must have verified the
// delivery signature first.
func (s *MongoStorage) RoutesByRemote(ctx context.Context, remote string) ([]model.Route, error) {
	filter := bson.D{
		{Key: "kind", Value: model.RouteGitRemote},
		{Key: "pattern", Value: remote},
		// A repo proposed by a token is not the project's until the owner
		// confirms it: no GitHub event may reach its project (HERO-271).
		{Key: "status", Value: bson.D{{Key: "$ne", Value: model.RouteStatusPending}}},
	}
	cur, err := s.routes.Find(ctx, filter)
	if err != nil {
		return nil, fmt.Errorf("find routes by remote: %w", err)
	}
	var out []model.Route
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode routes by remote: %w", err)
	}
	return out, nil
}
