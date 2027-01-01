// Package main — automerge.go registers the auto-merge workflow (HERO-171):
// when a check run completes on the head of an agent PR whose project opted
// in, the hub starts "automerge.pr" and this worker re-checks every condition
// and, if all hold, squash-merges the PR as the GitHub App. It is off when
// the App key is not configured.
package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	eventstore "iamhero.dev/internal/agentevent/storage"
	"iamhero.dev/internal/apps/config"
	auditstorage "iamhero.dev/internal/audit/storage"
	"iamhero.dev/internal/automerge"
	deliverystore "iamhero.dev/internal/delivery/storage"
	epicqasvc "iamhero.dev/internal/epicqa/service"
	epicqastore "iamhero.dev/internal/epicqa/storage"
	"iamhero.dev/internal/event"
	githubapp "iamhero.dev/internal/github"
	"iamhero.dev/internal/mergeclose"
	"iamhero.dev/internal/prci"
	"iamhero.dev/internal/prcommits"
	"iamhero.dev/internal/prheads"
	projectstore "iamhero.dev/internal/project/storage"
	"iamhero.dev/internal/prtasks"
	"iamhero.dev/internal/reaction"
	runnersvc "iamhero.dev/internal/runner/service"
	runnerstore "iamhero.dev/internal/runner/storage"
	"iamhero.dev/internal/task"
	tasksvc "iamhero.dev/internal/task/service"
	taskstore "iamhero.dev/internal/task/storage"
	tierwire "iamhero.dev/internal/tasktier/wire"
	"iamhero.dev/internal/testtrain"
	"iamhero.dev/internal/tierdiff"
	"iamhero.dev/pkg/mg"
)

// startupTimeout bounds the one-time setup calls (index creation).
const startupTimeout = 30 * time.Second

// wireAutoMerge builds the activity and registers it on the main worker.
func wireAutoMerge(w worker.Worker, tc, runsClient client.Client, cfg *config.Config, ses *mg.Session, rdb *redis.Client, taskStorage *taskstore.MongoStorage,
	projStorage *projectstore.MongoStorage, budget runnersvc.ReviewBudget, pub event.Publisher, log *zap.Logger,
) error {
	if !mergesPRs(cfg) {
		log.Info("auto-merge off: the GitHub App key is not configured")
		return sweepFollowUps(w, tc, cfg, ses, rdb, taskStorage, projStorage, pub, log)
	}
	installs, err := newInstallations(ses, nil, log)
	if err != nil {
		return fmt.Errorf("auto-merge installations: %w", err)
	}
	app, err := githubapp.NewAppClient(cfg.GitHubApp.AppID, cfg.GitHubApp.PrivateKeyB64, installs)
	if err != nil {
		return fmt.Errorf("auto-merge github app client: %w", err)
	}
	keys, keysErr := cfg.Encrypt.Keyring()
	if keysErr != nil {
		log.Warn("GitHub token cache unavailable", zap.Error(keysErr))
	}
	app.WithTokenCache(rdb, keys, log)
	// The task and comment services, so a status change or a comment made by
	// auto-merge has the same history, events and live updates as any other.
	tSvc, err := tasksvc.New(tasksvc.Config{
		EpicGate: &epicqasvc.Gate{Records: epicqastore.New(ses), Tasks: taskStorage},
		Storage:  taskStorage, ProjectStorage: projStorage, Publisher: pub,
		AuditService: auditstorage.NewMongoStorage(ses, log), Logger: log,
	})
	if err != nil {
		return fmt.Errorf("auto-merge task service: %w", err)
	}
	if keys != nil && rdb != nil {
		if err = registerRunnerGit(w, ses, projStorage, tSvc, app, log); err != nil {
			return fmt.Errorf("runner GitHub operations: %w", err)
		}
	}
	cSvc, err := tasksvc.NewCommentService(tasksvc.CommentConfig{
		Storage: taskstore.NewCommentMongoStorage(ses, log), TaskStorage: taskStorage, Publisher: pub, Logger: log,
	})
	if err != nil {
		return fmt.Errorf("auto-merge comment service: %w", err)
	}
	tSvc.SetNotes(cSvc) // a parent that stays open says why
	// The tier gate: the same service as the hub's, so the switch, the set and
	// the recorded actual tier are one thing.
	tierCtx, cancel := context.WithTimeout(context.Background(), startupTimeout)
	defer cancel()
	tiers, err := tierwire.Build(tierCtx, ses, true, log)
	if err != nil {
		return fmt.Errorf("auto-merge tier gate: %w", err)
	}
	// A merge moves the task to review in this process, so the waiter's task
	// service starts the actual-tier read too, like the hub's does.
	hook := reaction.Hook{
		Next:  tierdiff.NewStarter(tc, cfg.Temporal.TaskQueue, tiers).WithLogger(log),
		Start: &reaction.Starter{TC: tc, Queue: cfg.Temporal.TaskQueue, Ask: testtrain.Asker(ses, cfg.TestTrain.On)},
	}
	tSvc.SetReviewHook(hook)
	said := deliverystore.NewSaid(ses)
	if err = said.EnsureIndexes(tierCtx); err != nil {
		return fmt.Errorf("auto-merge comment keys: %w", err)
	}
	tasks := automerge.ServiceTasks{Tasks: tSvc, Comments: cSvc}
	runs := automerge.StorageRuns{Store: runnerstore.NewRunStorage(ses)}
	registerTierDiff(w, ses, app, tasks, runs, tiers, log)
	refresher, err := tierwire.NewRefresher(ses, githubapp.TierFiles{App: app}, tiersChanged(pub, log), log)
	if err != nil {
		return fmt.Errorf("tier refresh: %w", err)
	}
	settings := autoMergeSettings{defaults: runnerstore.NewDefaultStorage(ses), routes: eventstore.NewMongoStorage(ses)}
	records := deliverystore.New(ses)
	registerTierLabels(tierCtx, w, tc, cfg, ses, app, tiers, log)
	// A PR that waited for the tier file is judged again when it was read.
	waker := &automerge.Waker{Records: records, Start: automerge.NewStarter(tc, cfg.Temporal.TaskQueue, settings.Enabled)}
	if err = registerTierRefresh(tierCtx, w, tc, cfg.Temporal.TaskQueue, tierwire.NewRepoUses(ses, projStorage), refresher, waker, log); err != nil {
		log.Warn("daily tier refresh unavailable", zap.Error(err))
	}
	if err = registerRelease(tierCtx, w, tc, cfg, ses, app, projStorage, pub, log); err != nil {
		log.Warn("hourly release read unavailable", zap.Error(err))
	}
	predict := usualPrediction(cfg.LLM, func() task.CreateHook { return tierStarter(tc, cfg, ses, tiers, log) })
	filer, err := scanFiler(taskStorage, taskStorage, projStorage, auditstorage.NewMongoStorage(ses, log), predict, &epicqasvc.Gate{Records: epicqastore.New(ses), Tasks: taskStorage}, tiers, pub, log)
	if err != nil {
		return err
	}
	if err = registerScans(tierCtx, w, tc, cfg, ses, app, projStorage, budget, pub, filer, log); err != nil {
		log.Warn("security scans unavailable", zap.Error(err))
	}
	if err = registerPublish(w, cfg, ses, app, tSvc, taskStorage, pub, log); err != nil {
		return err
	}
	moves := &reaction.HeadMoved{Hook: hook, Tasks: taskStorage, Records: records}
	deps := &reactionDeps{
		app: app, tiers: tiers, settings: settings, tasks: tasks, comments: cSvc, said: said, runs: runsClient, rdb: rdb, projects: projStorage, pub: pub, budget: budget, moves: moves,
	}
	reviews, holds, err := wireReactions(tierCtx, w, tc, cfg, ses, deps, log)
	if err != nil {
		return fmt.Errorf("automatic reviews: %w", err)
	}
	merged := &mergeclose.Starter{TC: tc, Queue: cfg.Temporal.TaskQueue}
	err = wireMergeClose(w, tc, cfg, ses, &closeDeps{
		taskStorage: taskStorage, projects: projStorage, pub: pub, comments: cSvc, records: records, said: said, tiers: tiers, reviews: holds, rdb: rdb,
	}, log)
	if err != nil {
		return err
	}
	prcommits.Register(w, &prcommits.Activity{GitHub: githubapp.PRCommitsAPI{App: app}, Records: records, Looks: merged})
	prci.Register(w, &prci.Activity{GitHub: githubapp.PRCIAPI{App: app, CIApps: cfg.GitHubApp.CI.List()}, Records: records, Publisher: pub},
		&prci.Sweep{Records: records, Reads: &prci.Starter{TC: tc, Queue: cfg.Temporal.TaskQueue}})
	if err = prci.EnsureSweep(tierCtx, tc, cfg.Temporal.TaskQueue); err != nil {
		log.Warn("regular look for results of checks unavailable", zap.Error(err))
	}
	prtasks.Register(w, &prtasks.Activity{GitHub: githubapp.PRCommitsAPI{App: app}, Pulls: githubapp.PRHeadsAPI{App: app}, Records: records, Tasks: taskStorage, Merged: merged})
	openPRs := &automerge.OpenPRs{Records: records, Start: waker.Start, Merged: merged}
	if err = wireRepoFiles(tierCtx, w, ses, rdb, app, taskStorage, projStorage, pub, log); err != nil {
		return fmt.Errorf("linked repo files: %w", err)
	}
	automerge.RegisterProject(w, openPRs)
	act := &automerge.Activity{
		Reviewing: &deps.blocked,
		Tiers:     tiers,
		Reviews:   reviews,
		GitHub:    githubapp.MergeAPI{App: app},
		Tasks:     tasks,
		Settings:  settings,
		Runs:      runs,
		Records:   records,
		Merged:    merged,
		Said:      said,
		Log:       log.Named("automerge"),
		CIApps:    cfg.GitHubApp.CI.List(),
		Changed:   deliveryChanged(pub, log),
	}
	automerge.Register(w, act)
	sweep := &automerge.Sweep{Projects: settings.projects, Records: records, Tasks: tasks, Reviews: reviews, Start: automerge.NewStarter(tc, cfg.Temporal.TaskQueue, settings.Enabled)}
	sweep.Register(w)
	if err = automerge.EnsureSweep(tierCtx, tc, cfg.Temporal.TaskQueue); err != nil {
		log.Warn("regular look at the open pull requests unavailable", zap.Error(err))
	}
	prheads.Register(w, &prheads.Activity{
		GitHub: githubapp.PRHeadsAPI{App: app}, Records: records, Moves: moves, Judge: openPRs.Task, Unlabel: act.DropCILabel, Merged: merged, Publisher: pub,
	})
	log.Info("auto-merge activity registered")
	return nil
}

// autoMergeSettings reads a project's opt-in and repos without the hub's
// services (the waiter has none of them).
type autoMergeSettings struct {
	defaults *runnerstore.DefaultStorage
	routes   *eventstore.MongoStorage
}

var _ automerge.Settings = autoMergeSettings{}

// Enabled: the project's run defaults row says auto-merge; no row = off.
func (s autoMergeSettings) Enabled(ctx context.Context, projectID bson.ObjectID) (bool, error) {
	row, err := s.defaults.ForProject(ctx, projectID)
	if errors.Is(err, runnerstore.ErrNoRunDefault) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return row.AutoMerge, nil
}

// projects are those of all tenants that turned auto-merge on.
func (s autoMergeSettings) projects(ctx context.Context) ([]automerge.ProjectInput, error) {
	rows, err := s.defaults.WithAutoMergeAnywhere(ctx)
	out := make([]automerge.ProjectInput, 0, len(rows))
	for _, r := range rows {
		out = append(out, automerge.ProjectInput{TenantID: r.TenantID, ProjectID: r.ProjectID.Hex()})
	}
	return out, err
}

// RequiredChecks: the check names the project requires on a PR head.
func (s autoMergeSettings) RequiredChecks(ctx context.Context, projectID bson.ObjectID) ([]string, error) {
	row, err := s.defaults.ForProject(ctx, projectID)
	if errors.Is(err, runnerstore.ErrNoRunDefault) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return row.RequiredChecks, nil
}
