package task

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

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

// CloseHold says why an agent may not close the task yet: a review it waits for
// is not done, or did not say ok. "" = nothing holds it. A person passes it, and
// the audit log says so.
type CloseHold interface {
	HoldsClose(ctx context.Context, t *model.Task) (why string, err error)
}

// HandOverGate refuses the move of a task to review where a pull request has to come with
// it: only report_progress looks for that. A person passes it. page: the answer draws a
// page, so nothing outside iamhero may be asked.
type HandOverGate interface {
	CheckMoveToReview(ctx context.Context, t *model.Task, page bool) error
}

// HandOvers hears about a report that hands a task over. The task may be in
// review already, so no status change tells about it.
type HandOvers interface {
	HandedOver(ctx context.Context, taskID bson.ObjectID) error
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
