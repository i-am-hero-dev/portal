package service

import (
	"context"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

// checkSubtasksClosed refuses a move to done while direct subtasks are open
// (not done or cancelled), unless the caller confirmed it (HERO-131).
func (s *TaskService) checkSubtasksClosed(ctx context.Context, t *model.Task, input *task.UpdateInput) error {
	if input.CloseWithOpenSubtasks {
		return nil
	}
	subs, err := s.ListSubtasks(ctx, t.ID.Hex())
	if err != nil {
		return err
	}
	var open []string
	for _, st := range subs {
		if !model.IsClosed(st.Status) && !model.IsParked(st.Status) { // someday ideas do not hold it open
			open = append(open, st.Key)
		}
	}
	if len(open) == 0 {
		return nil
	}
	return &task.OpenSubtasksError{Keys: open}
}
