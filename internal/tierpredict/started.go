package tierpredict

import (
	"context"

	taskmodel "iamhero.dev/internal/task/model"
)

// Noter leaves a note on a task, as the tier prediction. Optional: without it
// a skipped split is only recorded on the run (the Tier block's status line).
type Noter interface {
	Note(ctx context.Context, taskID, text string) error
}

// workStartedWhy says why a split no longer makes sense for t because its
// work has begun, or "" while it has not. Subtasks of a split are meant to be
// done instead of the task; once the task is being built, in review or done,
// or an agent holds it, they would only duplicate work that exists (the
// owner's one answer accepted a split on tasks whose first steps were already
// committed). The check is on the task as it is now, not as it was when the
// split was proposed.
func workStartedWhy(t *taskmodel.Task) string {
	switch t.Status {
	case taskmodel.StatusInProgress, taskmodel.StatusReview, taskmodel.StatusDone:
		return "work on the task has started (status " + t.Status + ")"
	}
	if t.Claim != nil {
		return "work on the task has started (an agent holds it)"
	}
	return ""
}

// skippedNote is the note left on the task when its split was not made.
func skippedNote(why string) string {
	return "Tier split skipped: " + why + ", so no subtasks were created. Split it by hand if it is still needed."
}
