package apps

import (
	"context"
	"time"

	"github.com/redis/go-redis/v9"
	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/automerge"
	deliverystore "iamhero.dev/internal/delivery/storage"
	githubapp "iamhero.dev/internal/github"
	"iamhero.dev/internal/mcpserver"
	runnerhandlers "iamhero.dev/internal/runner/handlers"
	runnerstore "iamhero.dev/internal/runner/storage"
	"iamhero.dev/internal/runner/tags"
	tasksvc "iamhero.dev/internal/task/service"
	"iamhero.dev/internal/taskpr"
	prstore "iamhero.dev/internal/taskpr/storage"
	"iamhero.dev/pkg/mg"
)

// taskPRDeps is what the pull requests of tasks need from the hub.
type taskPRDeps struct {
	installs githubapp.Installations
	routes   tags.RouteLister
	tasks    *tasksvc.TaskService
	runners  *runnerhandlers.Handler
}

// newTaskPRs lets sessions open the pull requests of their tasks, and has a move to
// review look for one; nil without the
// GitHub App.
func newTaskPRs(ses *mg.Session, rdb *redis.Client, tc client.Client, cfg *config.Config, d *taskPRDeps, log *zap.Logger) mcpserver.PullRequests {
	setHandBackGate(ses, d.tasks, log)
	gh, ok := wireRunnerApp(cfg, rdb, d.installs, log).(githubapp.RunnerDelivery)
	if !ok {
		return nil
	}
	policies := prstore.NewPolicies(ses)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := policies.EnsureIndexes(ctx); err != nil {
		log.Warn("repo pull request policy indexes", zap.Error(err))
	}
	records := deliverystore.New(ses)
	s := &taskpr.Service{
		GitHub: githubapp.TaskPRs{App: gh.AppClient}, Records: records, Policies: policies, Projects: records,
		Runs:  automerge.StorageRuns{Store: runnerstore.NewRunStorage(ses)},
		Repos: confirmedRepos(d.routes), Links: d.tasks, Log: log.Named("taskpr"),
	}
	if mergesPRs(tc, cfg) && d.runners != nil && d.runners.RunDefaults() != nil {
		s.Judge = automerge.NewStarter(tc, cfg.Temporal.TaskQueue, d.runners.RunDefaults().AutoMergeEnabled)
	}
	if mergesPRs(tc, cfg) {
		s.Labels = tierLabels(tc, cfg)
	}
	d.tasks.SetHandOverGate(s)
	return s
}
