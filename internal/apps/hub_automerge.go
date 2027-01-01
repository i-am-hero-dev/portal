package apps

import (
	"context"

	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/automerge"
	deliverystore "iamhero.dev/internal/delivery/storage"
	"iamhero.dev/internal/live"
	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/mergeclose"
	"iamhero.dev/internal/prci"
	"iamhero.dev/internal/prcommits"
	"iamhero.dev/internal/prtasks"
	runnerhandlers "iamhero.dev/internal/runner/handlers"
	runnersvc "iamhero.dev/internal/runner/service"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/mg"
)

// mergesPRs reports whether the waiter merges pull requests: it needs Temporal
// and the GitHub App key.
func mergesPRs(tc client.Client, cfg *config.Config) bool {
	return tc != nil && cfg.GitHubApp.AppID != "" && cfg.GitHubApp.PrivateKeyB64 != ""
}

// wireAutoMerge lets a completed check run on an agent PR, and a project that
// turns auto-merge on, start the auto-merge workflow in the waiter. The
// per-project opt-in is asked on every trigger, so a project that did not opt in
// starts nothing. The commits of a merged PR are read there too, and a task whose PRs
// are all merged is closed there, for every project.
func wireAutoMerge(app *fiber.App, ses *mg.Session, d *runnerDeps, cfg *config.Config, defaults *runnersvc.RunDefaults, log *zap.Logger) error {
	if d.deliveries == nil || !mergesPRs(d.temporal, cfg) {
		log.Info("auto-merge of agent PRs and the commits of merged ones off: needs Temporal and the GitHub App key")
		return nil
	}
	d.deliveries.SetMergedCommits(&prcommits.Starter{TC: d.temporal, Queue: cfg.Temporal.TaskQueue})
	d.deliveries.SetCIResults(&prci.Starter{TC: d.temporal, Queue: cfg.Temporal.TaskQueue})
	d.deliveries.SetPRTasks(&prtasks.Starter{TC: d.temporal, Queue: cfg.Temporal.TaskQueue})
	d.deliveries.SetMergeLooks(&mergeclose.Starter{TC: d.temporal, Queue: cfg.Temporal.TaskQueue})
	start := automerge.NewStarter(d.temporal, cfg.Temporal.TaskQueue, defaults.AutoMergeEnabled)
	d.deliveries.SetAutoMerge(start)
	d.deliveries.SetLabelLooks(tierLabels(d.temporal, cfg))
	d.deliveries.SetBaseMoves(start)
	defaults.OnAutoMerge(func(ctx context.Context, projectID bson.ObjectID) {
		if err := start.Project(ctx, projectID); err != nil {
			logctx.L(ctx, log).Warn("open pull requests not judged after auto-merge was turned on", zap.String("project", projectID.Hex()), zap.Error(err))
		}
	})
	if d.events == nil {
		return nil
	}
	builds := &automerge.BuildEvents{Records: deliverystore.New(ses), Start: start}
	if err := startEvents(app, d.events, "automerge-builds", []string{live.DeliveryChangedTopic}, builds.On, log); err != nil {
		return err
	}
	// A report, a verdict or a changed list may be what a held pull request waits for.
	held := &automerge.ScenarioEvents{Records: deliverystore.New(ses), Start: start}
	return startEvents(app, d.events, "automerge-scenarios", []string{"task.updated"}, held.On, log)
}

// newMerges has a verdict judge the open pull requests of its task; nil where
// nothing is merged.
func newMerges(ses *mg.Session, tc client.Client, cfg *config.Config, runners *runnerhandlers.Handler) mcpserver.Merges {
	if !mergesPRs(tc, cfg) || runners == nil || runners.RunDefaults() == nil {
		return nil
	}
	return &automerge.OpenPRs{
		Records: deliverystore.New(ses), Start: automerge.NewStarter(tc, cfg.Temporal.TaskQueue, runners.RunDefaults().AutoMergeEnabled),
		Merged: &mergeclose.Starter{TC: tc, Queue: cfg.Temporal.TaskQueue},
	}
}
