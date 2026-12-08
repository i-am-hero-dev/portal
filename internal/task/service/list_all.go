package service

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/project"
	"iamhero.dev/internal/task/model"
)

// allFinder is the storage query for a project's tasks with subtasks; the
// Mongo storage has it (kept off task.Storage so its mocks stay as they are).
type allFinder interface {
	FindAllByProjectID(ctx context.Context, projectID bson.ObjectID) ([]*model.Task, error)
}

// ListAll returns a project's tasks including subtasks (List has only the
// top-level ones). A storage without the query falls back to List.
func (s *TaskService) ListAll(ctx context.Context, projectID string) ([]*model.Task, error) {
	f, ok := s.storage.(allFinder)
	if !ok {
		return s.List(ctx, projectID)
	}
	oid, err := bson.ObjectIDFromHex(projectID)
	if err != nil {
		return nil, project.ErrProjectNotFound
	}
	return f.FindAllByProjectID(ctx, oid)
}
