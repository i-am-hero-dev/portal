package service

import (
	"context"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

// checkSubtasksClosed refuses a move to done while direct subtasks are open
// (not done or cancelled) or a pull request is not merged, unless the caller
// confirmed it.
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
	// An agent was refused before (checkOpenPulls). A person may close all the same, but
	// not without knowing: a failed read is no "none is open".
	pulls, err := s.openPulls(ctx, t)
	if err != nil {
		return err
	}
	if len(open) == 0 && len(pulls) == 0 {
		return nil
	}
	return &task.OpenSubtasksError{Keys: open, Pulls: pulls}
}
