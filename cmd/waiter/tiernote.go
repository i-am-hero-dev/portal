package main

import (
	"context"
	"fmt"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// tierNoter leaves the tier prediction's notes as task comments.
type tierNoter struct{ comments task.CommentService }

func (n tierNoter) Note(ctx context.Context, taskID, text string) error {
	if _, err := n.comments.CreateTyped(ctx, taskID, text, taskmodel.CommentNote); err != nil {
		return fmt.Errorf("comment on task: %w", err)
	}
	return nil
}
