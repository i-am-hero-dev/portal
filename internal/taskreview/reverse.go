package taskreview

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// ReverseStore is the task storage as the owner's decisions need it.
type ReverseStore interface {
	SwapPRDReview(ctx context.Context, taskID bson.ObjectID, gen string, from []string, to *taskmodel.PRDReview) (bool, error)
}

// Reverser carries out the owner's two decisions on a verdict: undo it, or
// accept a "partly" verdict's proposed scope. Only a person can: agents and
// the system have no way to overrule the owner's reading of the goals, nor the
// reviewer's.
//
// Both change the review first, by a compare-and-set on the run and its state,
// and touch the task only after that write won. A verdict that changed since
// the owner's page loaded therefore stops the decision before the task is
// touched; if the task write itself fails, the review is put back.
type Reverser struct {
	Tasks    Tasks
	Comments Comments
	Store    ReverseStore
	Log      *zap.Logger
}

// changedStates are the verdicts that may have changed the task.
var changedStates = []string{taskmodel.PRDReviewPartly, taskmodel.PRDReviewNotNow, taskmodel.PRDReviewAgainst}

// Reversible reports whether there is something to put back: a park or a
// cancel, or a proposed scope that was accepted. A proposal not yet accepted
// changed nothing, so there is nothing to reverse.
func Reversible(t *taskmodel.Task) bool {
	r := t.PRDReview
	if r == nil {
		return false
	}
	switch r.State {
	case taskmodel.PRDReviewNotNow, taskmodel.PRDReviewAgainst:
		return true
	case taskmodel.PRDReviewPartly:
		return r.RewriteAccepted
	}
	return false
}

// Acceptable reports whether the task has a proposed scope waiting for the owner.
func Acceptable(t *taskmodel.Task) bool {
	r := t.PRDReview
	return r != nil && r.State == taskmodel.PRDReviewPartly && !r.RewriteAccepted && (r.RewriteTitle != "" || r.RewriteDescription != "")
}

func ownerOnly(ctx context.Context, what string) error {
	if actor.FromContext(ctx, tenant.Get(ctx)).Type != actor.TypeUser {
		return errx.Forbidden("only the owner can " + what)
	}
	return nil
}

// Reverse puts the task back as the agent made it and records the reversal.
func (r *Reverser) Reverse(ctx context.Context, t *taskmodel.Task) error {
	if err := ownerOnly(ctx, "reverse a review verdict"); err != nil {
		return err
	}
	if !Reversible(t) {
		return errx.Validation("this task has no review verdict to reverse")
	}
	old := t.PRDReview
	reversed := &taskmodel.PRDReview{
		State: taskmodel.PRDReviewReversed, Reason: "the owner reversed the verdict (" + stateWords(old.State) + ")", At: utc.Now(), Applied: true,
	}
	if err := r.swap(ctx, t, changedStates, reversed); err != nil {
		return err
	}
	if err := r.putBack(ctx, t, old); err != nil {
		r.undo(ctx, t, old, reversed.State)
		return err
	}
	return r.comment(ctx, t, "The owner reversed the review verdict ("+stateWords(old.State)+"): the task is back as the agent made it.")
}

// Accept writes the reviewer's proposed scope to the task. It is the owner's
// decision to take the reviewer's text, which no one else has checked.
func (r *Reverser) Accept(ctx context.Context, t *taskmodel.Task) error {
	if err := ownerOnly(ctx, "accept a proposed scope"); err != nil {
		return err
	}
	if !Acceptable(t) {
		return errx.Validation("this task has no proposed scope to accept")
	}
	old := t.PRDReview
	accepted := *old
	accepted.RewriteAccepted = true
	if err := r.swap(ctx, t, []string{taskmodel.PRDReviewPartly}, &accepted); err != nil {
		return err
	}
	in := &task.UpdateInput{}
	if old.RewriteDescription != "" && old.RewriteDescription != t.Description {
		in.Description = &old.RewriteDescription
	}
	if old.RewriteTitle != "" && old.RewriteTitle != t.Title {
		in.Title = &old.RewriteTitle
	}
	if in.Title != nil || in.Description != nil {
		if _, err := r.Tasks.Update(ctx, t.ID.Hex(), in); err != nil {
			r.undo(ctx, t, old, taskmodel.PRDReviewPartly)
			return fmt.Errorf("write the accepted scope: %w", err)
		}
	}
	return r.comment(ctx, t, "The owner accepted the reviewer's narrower scope.")
}

// swap is the compare-and-set: the review changes only if it is still the run
// the owner saw, in one of the given states.
func (r *Reverser) swap(ctx context.Context, t *taskmodel.Task, from []string, to *taskmodel.PRDReview) error {
	won, err := r.Store.SwapPRDReview(ctx, t.ID, t.PRDReview.Gen, from, to)
	if err != nil {
		return err
	}
	if !won {
		return errx.Conflict("the review of this task changed while you were looking: reload the page")
	}
	return nil
}

// undo puts the review back after the task write failed, so the owner can try
// again. A failure here is logged: the review then shows the new state while
// the task is unchanged, and the owner sees both on the page.
func (r *Reverser) undo(ctx context.Context, t *taskmodel.Task, old *taskmodel.PRDReview, from string) {
	won, err := r.Store.SwapPRDReview(ctx, t.ID, old.Gen, []string{from}, old)
	if (err != nil || !won) && r.Log != nil {
		logctx.L(ctx, r.Log).Error("put the PRD review back failed", zap.String("task", t.Key), zap.Bool("won", won), zap.Error(err))
	}
}

func (r *Reverser) comment(ctx context.Context, t *taskmodel.Task, text string) error {
	if _, err := r.Comments.CreateTyped(ctx, t.ID.Hex(), text, taskmodel.CommentSystem); err != nil {
		return fmt.Errorf("comment the decision: %w", err)
	}
	return nil
}

// putBack undoes what the verdict did to the task itself.
func (r *Reverser) putBack(ctx context.Context, t *taskmodel.Task, rev *taskmodel.PRDReview) error {
	in := &task.UpdateInput{}
	switch rev.State {
	case taskmodel.PRDReviewPartly:
		if rev.OriginalDescription == "" {
			return nil
		}
		in.Description = &rev.OriginalDescription
		if rev.OriginalTitle != "" {
			in.Title = &rev.OriginalTitle
		}
	case taskmodel.PRDReviewNotNow, taskmodel.PRDReviewAgainst:
		if t.Status != taskmodel.StatusSomeday && t.Status != taskmodel.StatusCancelled {
			return nil // the owner already moved it
		}
		todo := taskmodel.StatusTodo
		in.Status = &todo
	}
	if _, err := r.Tasks.Update(ctx, t.ID.Hex(), in); err != nil {
		return fmt.Errorf("put the task back: %w", err)
	}
	return nil
}

// stateWords names a verdict in the owner's words.
func stateWords(state string) string {
	switch state {
	case taskmodel.PRDReviewPartly:
		return "partly fits"
	case taskmodel.PRDReviewNotNow:
		return "not now"
	case taskmodel.PRDReviewAgainst:
		return "against the goals"
	}
	return state
}
