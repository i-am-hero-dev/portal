package service

import (
	"context"
	"errors"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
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
// what to fix. "ok" leaves the status alone for the owner. The verdict of an
// automatic review goes to its record instead, which decides what follows.
func (s *Runs) Review(ctx context.Context, rn *model.Runner, runID string, rv *taskmodel.Review) error {
	id, err := bson.ObjectIDFromHex(runID)
	if err != nil {
		return runner.ErrRunNotFound
	}
	r, err := s.cfg.Runs.Get(ctx, rn.TenantID, id)
	if err != nil {
		return err
	}
	if err = runner.CheckLease(ctx, r); err != nil {
		return err
	}
	if r.RunnerID == nil || *r.RunnerID != rn.ID || !model.IsLive(r.State) || r.Mode != model.ModeAuto {
		return runner.ErrRunNotFound
	}
	ctx, cancel, err := admitEffect(ctx, s.cfg.Runs, r)
	if err != nil {
		return err
	}
	defer cancel()
	// Read before anybody can answer the review: a task handed over again after it
	// is in another round.
	seen, err := s.cfg.Tasks.GetByID(ctx, r.TaskID.Hex())
	if err != nil {
		return err
	}
	if r.Review != nil {
		if s.verdicts == nil {
			return errNoVerdicts
		}
		return s.verdicts.Settle(ctx, r.Review.Reaction, r.ID, rv, seen.Round())
	}
	if s.reviewer == nil || s.status == nil {
		return errx.Forbidden("runner reviews are not enabled on this hub")
	}
	rv.StartedAt = r.CreatedAt
	// The id of the run makes a second post of it find the first one.
	if _, err = s.reviewer.CreateReview(taskmodel.WithReviewFiling(ctx, r.ID), r.TaskID.Hex(), rv); err != nil && !errors.Is(err, task.ErrCommentExists) {
		return err
	}
	if rv.Verdict != taskmodel.ReviewBack || seen.WorkStatus() != taskmodel.StatusReview {
		return nil
	}
	if r.TaskRound == nil {
		logctx.L(ctx, s.cfg.Log).Warn("a back moves nothing: its run does not say which hand-over it judged", zap.String("run", r.ID.Hex()), zap.String("task", seen.Key))
		return nil
	}
	_, err = task.UpdateCompared(ctx, readAndMove{s.cfg.Tasks, s.status}, r.TaskID.Hex(), func(t *taskmodel.Task) (*task.UpdateInput, error) {
		// The check judged the hand-over it was leased for: a task handed over again since,
		// even before the verdict came, is another round that this back says nothing
		// about. seen alone cannot tell: it was read after that.
		if t.MovedSince(seen) || t.Round() != *r.TaskRound {
			return nil, nil
		}
		todo := taskmodel.StatusTodo
		return &task.UpdateInput{Status: &todo, Checkoff: true}, nil
	})
	return err
}

// readAndMove is the task service as UpdateCompared needs it.
type readAndMove struct {
	Tasks
	TaskStatus
}
