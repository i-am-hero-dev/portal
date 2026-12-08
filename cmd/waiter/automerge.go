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
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	agentmodel "iamhero.dev/internal/agentevent/model"
	eventstore "iamhero.dev/internal/agentevent/storage"
	"iamhero.dev/internal/apps/config"
	auditstorage "iamhero.dev/internal/audit/storage"
	"iamhero.dev/internal/automerge"
	deliverystore "iamhero.dev/internal/delivery/storage"
	"iamhero.dev/internal/event"
	"iamhero.dev/internal/ghinstall"
	ghinstallstorage "iamhero.dev/internal/ghinstall/storage"
	githubapp "iamhero.dev/internal/github"
	projectstore "iamhero.dev/internal/project/storage"
	runnerstore "iamhero.dev/internal/runner/storage"
	"iamhero.dev/internal/runner/tags"
	tasksvc "iamhero.dev/internal/task/service"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/mg"
)

// wireAutoMerge builds the activity and registers it on the main worker.
func wireAutoMerge(w worker.Worker, cfg *config.Config, ses *mg.Session, taskStorage *taskstore.MongoStorage,
	projStorage *projectstore.MongoStorage, pub event.Publisher, log *zap.Logger,
) error {
	if cfg.GitHubApp.AppID == "" || cfg.GitHubApp.PrivateKeyB64 == "" {
		log.Info("auto-merge off: the GitHub App key is not configured")
		return nil
	}
	installs, err := ghinstall.New(ghinstallstorage.New(ses), nil, log)
	if err != nil {
		return fmt.Errorf("auto-merge installations: %w", err)
	}
	app, err := githubapp.NewAppClient(cfg.GitHubApp.AppID, cfg.GitHubApp.PrivateKeyB64, installs)
	if err != nil {
		return fmt.Errorf("auto-merge github app client: %w", err)
	}
	// The task and comment services, so a status change or a comment made by
	// auto-merge has the same history, events and live updates as any other.
	tSvc, err := tasksvc.New(tasksvc.Config{
		Storage: taskStorage, ProjectStorage: projStorage, Publisher: pub,
		AuditService: auditstorage.NewMongoStorage(ses, log), Logger: log,
	})
	if err != nil {
		return fmt.Errorf("auto-merge task service: %w", err)
	}
	cSvc, err := tasksvc.NewCommentService(tasksvc.CommentConfig{
		Storage: taskstore.NewCommentMongoStorage(ses, log), TaskStorage: taskStorage, Publisher: pub, Logger: log,
	})
	if err != nil {
		return fmt.Errorf("auto-merge comment service: %w", err)
	}
	automerge.Register(w, &automerge.Activity{
		GitHub:   githubapp.MergeAPI{App: app},
		Tasks:    automerge.ServiceTasks{Tasks: tSvc, Comments: cSvc},
		Settings: autoMergeSettings{defaults: runnerstore.NewDefaultStorage(ses), routes: eventstore.NewMongoStorage(ses)},
		Runs:     automerge.StorageRuns{Store: runnerstore.NewRunStorage(ses)},
		Records:  deliverystore.New(ses),
		Log:      log.Named("automerge"),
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

// Repos are the project's confirmed git remote rules (a pending repo never
// qualifies for auto-merge, HERO-271) as lowercase owner/name.
func (s autoMergeSettings) Repos(ctx context.Context, projectID bson.ObjectID) ([]string, error) {
	all, err := s.routes.ListRoutes(ctx)
	if err != nil {
		return nil, err
	}
	var out []string
	for i := range all {
		if all[i].ProjectID == projectID && all[i].Kind == agentmodel.RouteGitRemote && !all[i].IsPending() {
			out = append(out, strings.ToLower(tags.RepoName(all[i].Pattern)))
		}
	}
	return out, nil
}
