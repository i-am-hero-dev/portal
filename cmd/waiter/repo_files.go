package main

import (
	"context"

	"github.com/redis/go-redis/v9"
	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	"iamhero.dev/internal/attachment"
	"iamhero.dev/internal/entitlements"
	"iamhero.dev/internal/event"
	githubapp "iamhero.dev/internal/github"
	"iamhero.dev/internal/page"
	projectstore "iamhero.dev/internal/project/storage"
	"iamhero.dev/internal/repofile"
	taskstore "iamhero.dev/internal/task/storage"
	tierwire "iamhero.dev/internal/tasktier/wire"
	"iamhero.dev/pkg/mg"
)

// wireRepoFiles registers the workflow that copies the repo files tasks link to.
func wireRepoFiles(ctx context.Context, w worker.Worker, ses *mg.Session, rdb *redis.Client, app *githubapp.AppClient,
	tasks *taskstore.MongoStorage, projects *projectstore.MongoStorage, pub event.Publisher, log *zap.Logger,
) error {
	files := repofile.NewStore(ses)
	if err := files.EnsureIndexes(ctx); err != nil {
		return err
	}
	plans, err := newPlans(ses, projects, pub, log)
	if err != nil {
		return err
	}
	ents, err := entitlements.New(entitlements.Config{Plans: plans, Counters: entitlements.NewRedisCounters(rdb), Logger: log})
	if err != nil {
		return err
	}
	ents.SetStorageUsed(entitlements.SumStorage(attachment.New(ses).StorageUsed, page.New(ses, nil).StorageUsed, files.StorageUsed))
	repofile.Register(w, &repofile.Activity{
		GitHub: githubapp.RepoFiles{App: app}, Tasks: tasks, Files: files,
		Repos: tierwire.ConfirmedRepos(ses), CheckPlan: ents.CheckStorage,
		Changed: func(tenantID, taskID string) { publishObjectPanel(pub, log, tenantID, taskID, "links") },
		Log:     log.Named("repofile"),
	})
	return nil
}
