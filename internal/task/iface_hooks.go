package task

import (
	"context"
	"errors"

	"iamhero.dev/internal/task/model"
)

// CreateHook is told when a task was created, so work that needs a model or
// GitHub (predicting its tier) runs in the background and never slows or fails
// the creation. Optional.
type CreateHook interface {
	OnCreate(ctx context.Context, t *model.Task) error
}

// AnswerHook is told which stored answers were given to questions that carry a
// Ref, so code that asked a question for a purpose (a tier split proposal) can
// act on the owner's answer. Optional.
type AnswerHook interface {
	OnAnswered(ctx context.Context, t *model.Task, q *model.Question) error
}

// CreateHooks runs several create hooks in order. Every hook runs even when an
// earlier one failed; the errors are returned together.
type CreateHooks []CreateHook

// OnCreate implements CreateHook.
func (hs CreateHooks) OnCreate(ctx context.Context, t *model.Task) error {
	var errs []error
	for _, h := range hs {
		if err := h.OnCreate(ctx, t); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
