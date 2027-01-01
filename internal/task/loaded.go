package task

import (
	"context"

	"iamhero.dev/internal/task/model"
)

type loadedKey struct{}

// WithLoaded keeps a task the request has already read (and may see), so the
// parts of one page answer do not read it again. Only for requests that change
// nothing: a later GetByID returns this copy, not the stored state.
func WithLoaded(ctx context.Context, t *model.Task) context.Context {
	return context.WithValue(ctx, loadedKey{}, t)
}

// Loaded returns a copy of the task kept by WithLoaded when it is the one with
// this id. The copy is shallow: do not change its slices in place.
func Loaded(ctx context.Context, id string) (*model.Task, bool) {
	t, ok := ctx.Value(loadedKey{}).(*model.Task)
	if !ok || t.ID.Hex() != id {
		return nil, false
	}
	c := *t
	return &c, true
}
