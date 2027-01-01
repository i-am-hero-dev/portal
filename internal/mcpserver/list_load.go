package mcpserver

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// allTasks lists a project's tasks with subtasks (the task service has it).
type allTasks interface {
	ListAll(ctx context.Context, projectID string) ([]*taskmodel.Task, error)
}

// listProject is every task of a project, subtasks included: a status or
// tag filter must find a subtask such as HERO-157 too, not only top-level
// tasks (list_tasks returned [] for in_progress while subtasks were).
func (s *Server) listProject(ctx context.Context, pid string) ([]*taskmodel.Task, error) {
	if a, ok := s.cfg.Tasks.(allTasks); ok {
		return a.ListAll(ctx, pid)
	}
	return s.cfg.Tasks.List(ctx, pid)
}

type summaryReader interface {
	ListSummaries(context.Context, *task.SummaryFilter) ([]*taskmodel.Task, map[bson.ObjectID]string, error)
}

func (s *Server) taskSummaries(ctx context.Context, filter *task.SummaryFilter) ([]*taskmodel.Task, map[bson.ObjectID]string, error) {
	if reader, ok := s.cfg.Tasks.(summaryReader); ok {
		return reader.ListSummaries(ctx, filter)
	}
	var out []*taskmodel.Task
	keys := map[bson.ObjectID]string{}
	for _, id := range filter.ProjectIDs {
		rows, err := s.listProject(ctx, id.Hex())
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
