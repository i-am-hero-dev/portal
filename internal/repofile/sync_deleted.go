package repofile

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

// sweep drops the files of deleted tasks. Deleting a project deletes its tasks
// in one write, so nothing names them one by one.
func (a *Activity) sweep(ctx context.Context) error {
	ids, err := a.Files.TaskIDs(ctx)
	if err != nil {
		return err
	}
	for _, id := range ids {
		_, err := a.Tasks.FindByID(ctx, id)
		if errors.Is(err, task.ErrTaskNotFound) {
			err = a.Files.Keep(ctx, id, nil)
		}
		if err != nil {
			return fmt.Errorf("drop the repo files of deleted tasks: %w", err)
		}
	}
	return nil
}

// keeper is the part of Files that drops.
type keeper interface {
	Keep(ctx context.Context, taskID bson.ObjectID, links []string) error
}

// keepLinked drops the files that the task links no more, and all of them when it was
// deleted, also meanwhile: during the read, or during a start of it that failed.
// Nobody else may do it then: the sweep of its project saw no file of the task, or the
// sync that a removed link asks for never ran. A task deleted after this look has its
// files stored, so its sweep finds them.
//
// late are the links added between the look and the drop, which may have taken their
// answer: they have to be read again.
func keepLinked(ctx context.Context, tasks Tasks, files keeper, id bson.ObjectID) (gone bool, late []string, err error) {
	linked, gone, err := linkedNow(ctx, tasks, id)
	if err != nil {
		return false, nil, err
	}
	if err = files.Keep(ctx, id, linked); err != nil || gone {
		return gone, nil, err
	}
	now, gone, err := linkedNow(ctx, tasks, id)
	if err != nil {
		return false, nil, err
	}
	if gone {
		return true, nil, files.Keep(ctx, id, nil)
	}
	return false, slices.DeleteFunc(now, func(k string) bool { return slices.Contains(linked, k) }), nil
}

// linkedNow returns the files that the task links.
func linkedNow(ctx context.Context, tasks Tasks, id bson.ObjectID) (links []string, gone bool, err error) {
	t, err := tasks.FindByID(ctx, id)
	if errors.Is(err, task.ErrTaskNotFound) {
		return nil, true, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("look what the task links now: %w", err)
	}
	return model.FileKeys(t.Links), false, nil
}
