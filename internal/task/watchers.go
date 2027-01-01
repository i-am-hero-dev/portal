package task

import "context"

// Watchers tells several watchers about every change, in order. The agent
// inbox and the assignee notifier both listen to the same changes; each
// logs its own failures, so one never stops the next.
type Watchers []Watcher

// TaskChanged implements Watcher.
func (ws Watchers) TaskChanged(ctx context.Context, c Change) {
	for _, w := range ws {
		if w != nil {
			w.TaskChanged(ctx, c)
		}
	}
}
