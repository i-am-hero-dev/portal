package temporal

import (
	"context"

	"go.temporal.io/sdk/activity"

	"iamhero.dev/internal/runner/model"
)

// GoalRefresher gives a live hosted session a new goal version when its task
// or the project's rules changed.
type GoalRefresher interface {
	RefreshRun(ctx context.Context, r *model.Run) error
}

// SetGoalRefresher turns the goal check on.
func (a *Activities) SetGoalRefresher(g GoalRefresher) { a.goals = g }

// refreshGoal makes up for an edit whose own refresh failed, and picks up
// changed rules. It never delays the checks that end a run: a failure is
// logged and the next check tries again.
func (a *Activities) refreshGoal(ctx context.Context, r *model.Run) {
	if a.goals == nil {
		return
	}
	call, cancel := context.WithTimeout(ctx, stopTimeout)
	defer cancel()
	if err := a.goals.RefreshRun(call, r); err != nil {
		activity.GetLogger(ctx).Warn("session goal not refreshed, the next run check tries again",
			"run", r.ID.Hex(), "task", r.TaskKey, "error", err.Error())
	}
}
