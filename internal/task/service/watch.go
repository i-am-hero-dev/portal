package service

import (
	"context"

	"iamhero.dev/internal/task"
)

// notify tells the optional watcher (agent inbox) about a stored change.
func notify(ctx context.Context, w task.Watcher, c task.Change) {
	if w != nil {
		w.TaskChanged(ctx, c)
	}
}
