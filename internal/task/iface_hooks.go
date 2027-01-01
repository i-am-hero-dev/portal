package task

import (
	"context"
	"errors"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

// CreateHook is told when a task was created, so work that needs a model or
// GitHub (predicting its tier) runs in the background and never slows or fails
// the creation. Optional.
type CreateHook interface {
	OnCreate(ctx context.Context, t *model.Task) error
}

// ContentHook is told when a task's description or scenarios were changed, so
// the tier prediction can read the task again shortly after its creation.
// Optional.
type ContentHook interface {
	OnContentChanged(ctx context.Context, t *model.Task) error
}

// LinkFilesHook is told when the files that a task links to in a repo changed,
// so their stored copies are read or dropped in the background. added are the
// files (model.RepoFile.Key) that were linked now. Optional.
type LinkFilesHook interface {
	OnLinkFiles(ctx context.Context, taskID bson.ObjectID, added []string) error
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
