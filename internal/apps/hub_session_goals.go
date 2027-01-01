package apps

import (
	"go.uber.org/zap"

	runnersvc "iamhero.dev/internal/runner/service"
	runnerstore "iamhero.dev/internal/runner/storage"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/mg"
)

// wireSessionGoals gives hosted sessions their goal: the first one when a run
// is queued, a new version when the task's text changes.
func wireSessionGoals(ses *mg.Session, d *runnerDeps, runs *runnersvc.Runs, defaults *runnersvc.RunDefaults, log *zap.Logger) {
	goals := &runnersvc.SessionGoals{Store: runnerstore.NewRunStorage(ses), Tasks: taskstore.NewMongoStorage(ses, log), Rules: defaults}
	if d.live != nil {
		goals.Notify = d.live
	}
	runs.SetGoals(goals)
	d.tasks.SetHostedGoal(goals.Refresh)
}
