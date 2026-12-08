// Package storage — mongo_queries.go provides cross-tenant project queries
// used by Temporal cron activities. Extracted from mongo_storage.go to keep
// files under the 255-line limit.
package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/project/model"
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
