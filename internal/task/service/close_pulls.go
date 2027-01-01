package service

import (
	"context"
	"fmt"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// SetOpenPulls installs what knows the open pull requests of a task. Without it
// closing and the production checks do not look at them.
func (s *TaskService) SetOpenPulls(p task.PullStates) { s.pulls = p }

func (s *TaskService) openPulls(ctx context.Context, t *model.Task) ([]string, error) {
	if s.pulls == nil {
		return nil, nil
	}
	open, err := s.pulls.OpenPulls(ctx, []bson.ObjectID{t.ID})
	if err != nil {
		return nil, fmt.Errorf("read the pull requests of %s: %w", t.Key, err)
	}
	return task.PullNames(open[t.ID]), nil
}

// checkOpenPulls refuses everybody but a person while a pull request of the task
// is not merged, or merged and not on production yet: its work is done when it is there.
// One that was closed without a merge holds nothing. A person is asked first (checkSubtasksClosed).
func (s *TaskService) checkOpenPulls(ctx context.Context, t *model.Task) error {
	if byPerson(ctx) {
		return nil
	}
	open, err := s.openPulls(ctx, t)
	if err != nil {
		return err
	}
	if len(open) > 0 {
		return errx.Forbidden("pull request " + strings.Join(open, ", ") + " is not merged: when its merge is on production iamhero closes the task by itself when nothing else is open, or a person closes it")
	}
	if s.pulls == nil {
		return nil
	}
	merged, err := s.pulls.ToDeploy(ctx, t.ID)
	if err != nil {
		return fmt.Errorf("read what of %s is on production: %w", t.Key, err)
	}
	if len(merged) == 0 {
		return nil
	}
	return errx.Forbidden("pull request " + strings.Join(task.PullNames(merged), ", ") + " is merged and not on production yet: when the deploy marker has it iamhero closes the task by itself when nothing else is open, or a person closes it")
}
