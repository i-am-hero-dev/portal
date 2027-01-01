package service

import (
	"context"
	"errors"
	"fmt"

	"go.uber.org/zap"

	"iamhero.dev/internal/project"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/answerby"
	"iamhero.dev/pkg/logctx"
)

// undoIfProjectGone deletes the task just stored when its project was deleted
// since Create read it, and refuses the creation. It is one half of a pair: a
// delete of a project clears the tasks once more after the project is marked. So
// a task stored before the mark is found there, one stored after it is found here.
func (s *TaskService) undoIfProjectGone(ctx context.Context, t *model.Task) error {
	ctx = answerby.PastRequest(ctx) // the task is stored: a caller that left does not stop this
	proj, err := s.projectStorage.FindByID(ctx, t.ProjectID)
	if err != nil {
		// The task is stored and nothing says that its project is gone: an error
		// here would make the caller create it a second time.
		logctx.L(ctx, s.log).Warn("project not read again after a task was created", zap.String("key", t.Key), zap.Error(err))
		return nil
	}
	if proj.DeletedAt == nil {
		return nil
	}
	if err = s.storage.SoftDelete(ctx, t.ID); err != nil && !errors.Is(err, task.ErrTaskNotFound) {
		return fmt.Errorf("undo a task of a deleted project: %w", err)
	}
	return project.ErrProjectNotFound
}
