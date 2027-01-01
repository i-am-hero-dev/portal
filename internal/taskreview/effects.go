package taskreview

import (
	"context"
	"fmt"

	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/logctx"
)

// maxStatusReason is the longest reason the status history takes.
const maxStatusReason = 500

// finish does everything the stored verdict asks for and then marks it
// applied. A "partly" verdict changes nothing here: its narrower scope is only
// proposed and is written when the owner accepts it, because the reviewer's
// text has not been checked against the PRD by anyone. Each step is safe to run
// again: a status move is skipped when the task is no longer a todo (the owner
// moved it meanwhile). Only the comment can repeat, once, after a crash between
// it and the applied mark.
func (r *Reviewer) finish(ctx context.Context, t *taskmodel.Task) error {
	rev := t.PRDReview
	switch rev.State {
	case taskmodel.PRDReviewNotNow:
		if err := r.moveTo(ctx, t, taskmodel.StatusSomeday, rev.Reason); err != nil {
			return err
		}
	case taskmodel.PRDReviewAgainst:
		if err := r.moveTo(ctx, t, taskmodel.StatusCancelled, rev.Reason); err != nil {
			return err
		}
	}
	if _, err := r.Comments.CreateTyped(ctx, t.ID.Hex(), commentText(rev), taskmodel.CommentSystem); err != nil {
		return fmt.Errorf("comment the verdict: %w", err)
	}
	if err := r.Store.MarkPRDReviewApplied(ctx, t.ID, rev.Gen); err != nil {
		return err
	}
	logctx.L(ctx, r.Log).Info("task review applied", zap.String("task", t.Key), zap.String("verdict", rev.State))
	return nil
}

// moveTo parks or cancels a task that is still a todo; a task the owner has
// already moved is left where they put it.
func (r *Reviewer) moveTo(ctx context.Context, t *taskmodel.Task, status, reason string) error {
	if t.WorkStatus() != taskmodel.StatusTodo {
		return nil
	}
	why := clip(reason, maxStatusReason)
	if _, err := r.Tasks.Update(ctx, t.ID.Hex(), &task.UpdateInput{Status: &status, Reason: &why}); err != nil {
		return fmt.Errorf("move the task to %s: %w", status, err)
	}
	return nil
}

// commentText says the verdict in plain words, for the task's timeline. The
// reason is the model's text; comments are rendered as escaped markdown.
func commentText(rev *taskmodel.PRDReview) string {
	switch rev.State {
	case taskmodel.PRDReviewFits:
		return "Review against the project PRD: **fits**. " + rev.Reason
	case taskmodel.PRDReviewPartly:
		return "Review against the project PRD: **partly fits**. Only part of it serves the goals. The task is unchanged; the reviewer's narrower scope is proposed on the task page for the owner to accept. " + rev.Reason
	case taskmodel.PRDReviewNotNow:
		return "Review against the project PRD: **not now**, parked in someday. " + rev.Reason
	case taskmodel.PRDReviewAgainst:
		return "Review against the project PRD: **against the goals**, cancelled. " + rev.Reason
	}
	return "Review against the project PRD: **not reviewed**, the task was let through. " + rev.Reason
}
