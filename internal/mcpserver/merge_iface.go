package mcpserver

import (
	"context"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// Merger merges source tasks into a target task.
type Merger interface {
	Merge(ctx context.Context, targetID string, sourceIDs []string) (*taskmodel.Task, error)
}

// ParentMover updates a task whose input may move it under another parent
// (ParentTaskID "" = top level) and writes the history line of the move.
type ParentMover interface {
	Update(ctx context.Context, taskID string, input *task.UpdateInput) (*taskmodel.Task, error)
}
