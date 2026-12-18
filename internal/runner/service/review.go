package service

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// Reviewer stores a review on a task (the comment service).
type Reviewer interface {
	CreateReview(ctx context.Context, taskID string, r *taskmodel.Review) (*taskmodel.Comment, error)
}

// SetReviewer enables reviews posted by the runner (check@v1 runs).
func (s *Runs) SetReviewer(r Reviewer) { s.reviewer = r }

// Review posts the runner's independent review of the run's task as a
// review comment, like review_task does. A "back" verdict on a task in
// review moves it to todo: nobody is working on it, the findings say
// what to fix. "ok" leaves the status alone for the owner.
func (s *Runs) Review(ctx context.Context, rn *model.Runner, runID string, rv *taskmodel.Review) error {
	if s.reviewer == nil || s.status == nil {
		return errx.Forbidden("runner reviews are not enabled on this hub")
	}
	id, err := bson.ObjectIDFromHex(runID)
	if err != nil {
		return runner.ErrRunNotFound
	}
	r, err := s.cfg.Runs.Get(ctx, rn.TenantID, id)
	if err != nil {
		return err
	}
	if r.RunnerID == nil || *r.RunnerID != rn.ID || !model.IsLive(r.State) || r.Mode != model.ModeAuto {
		return runner.ErrRunNotFound
	}
	if _, err = s.reviewer.CreateReview(ctx, r.TaskID.Hex(), rv); err != nil {
		return err
	}
	if rv.Verdict != taskmodel.ReviewBack {
		return nil
	}
	t, err := s.cfg.Tasks.GetByID(ctx, r.TaskID.Hex())
	if err != nil || t.Status != taskmodel.StatusReview {
		return err
	}
	todo := taskmodel.StatusTodo
	_, err = s.status.Update(ctx, r.TaskID.Hex(), &task.UpdateInput{Status: &todo, Checkoff: true})
	return err
}
