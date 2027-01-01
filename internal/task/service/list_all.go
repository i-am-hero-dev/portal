package service

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/project"
	"iamhero.dev/internal/task"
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

// ListSummaries reads only fields needed for a list. The map has the keys of the
// listed tasks and of their parents and dependencies, also those that the filter
// leaves out or that are in another project the caller sees. A storage without
// the query gives every task of the projects: the caller filters again.
func (s *TaskService) ListSummaries(ctx context.Context, filter *task.SummaryFilter) ([]*model.Task, map[bson.ObjectID]string, error) {
	if f, ok := s.storage.(interface {
		FindSummaries(context.Context, *task.SummaryFilter) ([]*model.Task, map[bson.ObjectID]string, error)
	}); ok {
		return f.FindSummaries(ctx, filter)
	}
	var out []*model.Task
	keys := map[bson.ObjectID]string{}
	for _, id := range filter.ProjectIDs {
		rows, err := s.ListAll(ctx, id.Hex())
		if err != nil {
			return nil, nil, err
		}
		for _, row := range rows {
			keys[row.ID] = row.Key
		}
		out = append(out, rows...)
	}
	return out, keys, nil
}
