package testtrain

import (
	"context"
	"slices"

	taskmodel "iamhero.dev/internal/task/model"
)

// NotOver reports whether the review of the task has to wait. awaiting are the heads of its
// open pull requests that have no ok: one of them without open or failed tests is enough to
// review. Without any, the tests of every current commit count.
func (b *Board) NotOver(ctx context.Context, t *taskmodel.Task, awaiting []string) (bool, error) {
	soon, err := b.Unplanned(ctx, t)
	if err != nil || soon {
		return soon, err
	}
	all, err := b.OfTask(ctx, t.ID)
	if err != nil {
		return false, err
	}
	if len(awaiting) == 0 {
		return slices.ContainsFunc(all, func(s Standing) bool { return s.Open() || s.State() == Failed }), nil
	}
	// The same two questions as the refusal of a review of the commit.
	return !slices.ContainsFunc(awaiting, func(sha string) bool { return OpenKinds(all, sha) == "" && FailedKinds(all, sha) == "" }), nil
}
