package testtrain

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// OfProject is Board.Named over the repos of a project, the same for every process that
// reads tests. Without a source nobody plans tests, so no project names any.
func OfProject(from Source, repos func(ctx context.Context, projectID bson.ObjectID) ([]string, error)) func(context.Context, string, bson.ObjectID) (bool, error) {
	return func(ctx context.Context, tenantID string, projectID bson.ObjectID) (bool, error) {
		if from == nil {
			return false, nil
		}
		all, err := repos(ctx, projectID)
		if err != nil {
			return false, fmt.Errorf("list the project's repos: %w", err)
		}
		return Named(ctx, from, tenantID, all)
	}
}
