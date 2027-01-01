// Package storage — mongo_queries.go provides cross-tenant project queries
// used by Temporal cron activities. Extracted from mongo_storage.go to keep
// files under the 255-line limit.
package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/project/model"
	"iamhero.dev/pkg/mg"
)

// ListAllProjects returns ALL active projects across all tenants.
// No tenant isolation filter — used only by Temporal cron activities
// for cross-tenant scans (e.g., stale task detection).
func (s *MongoStorage) ListAllProjects(ctx context.Context) ([]*model.Project, error) {
	filter := bson.D{
		{Key: "deletedAt", Value: nil},
	}

	cursor, err := s.coll.Find(ctx, filter)
	if err != nil {
		return nil, fmt.Errorf("list all projects: %w", err)
	}
	defer cursor.Close(ctx)

	var projects []*model.Project
	if err = cursor.All(ctx, &projects); err != nil {
		return nil, fmt.Errorf("decode projects: %w", err)
	}
	return projects, nil
}

// UsedKeys returns which of keys a project of the tenant has or had. Not
// area-scoped: a key is unique in the whole tenant.
func (s *MongoStorage) UsedKeys(ctx context.Context, keys []string) (map[string]bool, error) {
	var found []string
	filter := mg.MustWithTenant(ctx, bson.D{{Key: "key", Value: bson.D{{Key: "$in", Value: keys}}}})
	if err := s.coll.Distinct(ctx, "key", filter).Decode(&found); err != nil {
		return nil, fmt.Errorf("find used project keys: %w", err)
	}
	used := make(map[string]bool, len(found))
	for _, key := range found {
		used[key] = true
	}
	return used, nil
}
