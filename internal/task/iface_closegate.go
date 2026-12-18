package task

import (
	"context"

	"iamhero.dev/internal/task/model"
)

// CloseGate says whether only a person may close a task: the task tier flag
// person_check with the project's tier gates on, or a tier not known yet while
// a hand-over's diff is being read. The tier service implements it; the task
// service asks it wherever a task becomes done.
type CloseGate interface {
	// CloseNeedsPerson reports the tier names that ask for a person (none
	// when the tier is just not known yet), and whether closing is locked to one.
	CloseNeedsPerson(ctx context.Context, t *model.Task) (names []string, needed bool, err error)
}

// ReviewHook is told when a task is handed over for review, so work that
// needs GitHub (reading the diff for the task tier) runs in the background and
// never slows or fails the status change. Optional.
type ReviewHook interface {
	// BeforeReview runs before the move to review is stored. It stages the
	// hand-over's mark on t (the tier is not known yet; t.PendingTier), which
	// storage.Update stores in the same update as the move, so that no one can
	// close the task in the gap between the move and the end of the read and
	// a move that fails to be stored leaves no mark. An error refuses the move.
	BeforeReview(ctx context.Context, t *model.Task) error
	// OnReview runs after the move is stored and starts the background read.
	OnReview(ctx context.Context, t *model.Task) error
}
