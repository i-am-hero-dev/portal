package service

import (
	"context"
	"errors"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// SetPublisher lets questions ask to publish a library. Without it (the default)
// such a question is refused.
func (s *TaskService) SetPublisher(p task.Publisher) { s.libraries = p }

// checkPublish refuses a question that asks to publish what a yes could not.
func (s *TaskService) checkPublish(ctx context.Context, t *model.Task, qs []model.Question) error {
	for i := range qs {
		q := &qs[i]
		switch {
		case q.Publish == nil:
			continue
		case s.libraries == nil:
			return errx.Validation("publish: this server publishes no library")
		case q.Recommended == "" || q.OwnerHands == "" || !q.Open() || len(q.Commits) > 0:
			return errx.Validation("publish goes with an open question that has a recommended answer and owner_hands, and no commits")
		}
		if err := s.libraries.CheckPublish(ctx, t, q.Publish); err != nil {
			return err
		}
	}
	return nil
}

// startPublish starts what the accepted answers publish, before they are stored: a
// start that fails is shown to the owner, who presses again. When the answer is not
// stored after it, the started work finds no yes and ends.
func (s *TaskService) startPublish(ctx context.Context, taskID string, ready []readyAnswer) error {
	for i := range ready {
		r := &ready[i]
		if r.q.Publish == nil || r.with != model.AnswerRecommended || !r.q.Open() {
			continue // an answered one is refused when it is stored
		}
		if s.libraries == nil {
			return errx.Conflict("publishing is off on this server now, so nothing was stored; answer in your own words or try later")
		}
		if err := s.libraries.StartPublish(ctx, taskID, r.q.ID); err != nil {
			var no *errx.Error
			if errors.As(err, &no) && no.Kind() == errx.KindForbidden {
				return err
			}
			return errx.Conflict("publishing could not be started, and your answer is not stored: press the button again in a minute").Wrap(err)
		}
	}
	return nil
}
