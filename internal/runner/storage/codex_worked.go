package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/mg"
)

// CodexWorked returns those of the tasks that a hosted Codex session ever ran
// on, however many runs they had since. Reviews of an epic are no work on it.
func (s *RunStorage) CodexWorked(ctx context.Context, taskIDs []bson.ObjectID) ([]bson.ObjectID, error) {
	if len(taskIDs) == 0 {
		return nil, nil
	}
	filter := mg.MustWithTenant(ctx, bson.D{
		{Key: "taskID", Value: bson.D{{Key: "$in", Value: taskIDs}}}, {Key: fieldPipeline, Value: model.CodexPipeline}, {Key: "reviewTasks", Value: nil},
	})
	var out []bson.ObjectID
	if err := s.coll.Distinct(ctx, "taskID", filter).Decode(&out); err != nil {
		return nil, fmt.Errorf("find the tasks Codex ran on: %w", err)
	}
	return out, nil
}
