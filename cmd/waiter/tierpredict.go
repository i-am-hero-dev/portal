// Package main — tierpredict.go registers the tier prediction: the workflow
// that predicts a new task's tier and the one that creates the subtasks of a
// split the owner accepted. It is off unless TIER_PREDICT_ENABLED is set and an
// LLM key is configured.
package main

import (
	"context"
	"fmt"

	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	auditstorage "iamhero.dev/internal/audit/storage"
	"iamhero.dev/internal/event"
	"iamhero.dev/internal/ghinstall"
	ghinstallstorage "iamhero.dev/internal/ghinstall/storage"
	githubapp "iamhero.dev/internal/github"
	projectstore "iamhero.dev/internal/project/storage"
	tasksvc "iamhero.dev/internal/task/service"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/internal/tasktier"
	tierwire "iamhero.dev/internal/tasktier/wire"
	"iamhero.dev/internal/tierpredict"
	"iamhero.dev/pkg/mg"
)

// wireTierPredict builds the predictor and the accepter and registers them.
// It returns the LLM client's close func.
func wireTierPredict(w worker.Worker, cfg *config.Config, ses *mg.Session, taskStorage *taskstore.MongoStorage,
	projStorage *projectstore.MongoStorage, pub event.Publisher, log *zap.Logger,
) (func(), error) {
	if !cfg.LLM.TierPredict {
		log.Info("tier prediction off: TIER_PREDICT_ENABLED is not set")
		return func() {}, nil
	}
	llmClient := buildWaiterLLMClient(cfg.LLM, log)
	if llmClient == nil {
		log.Info("tier prediction off: no LLM key")
		return func() {}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), startupTimeout)
	defer cancel()
	// The same set the hub resolves: the repo's tier.yaml is read when the
	// GitHub App is configured, exactly as the hub does.
	var files tasktier.Files
	if cfg.GitHubApp.AppID != "" && cfg.GitHubApp.PrivateKeyB64 != "" {
		installs, err := ghinstall.New(ghinstallstorage.New(ses), nil, log)
		if err != nil {
			return nil, fmt.Errorf("tier prediction installations: %w", err)
		}
		app, err := githubapp.NewAppClient(cfg.GitHubApp.AppID, cfg.GitHubApp.PrivateKeyB64, installs)
		if err != nil {
			return nil, fmt.Errorf("tier prediction github app client: %w", err)
		}
		files = githubapp.TierFiles{App: app}
	}
	tiers, err := tierwire.Build(ctx, ses, files, log)
	if err != nil {
		return nil, fmt.Errorf("tier prediction tier service: %w", err)
	}
	// A task service of its own: subtasks and questions made here get the same
	// history, events and live updates as any other.
	tasks, err := tasksvc.New(tasksvc.Config{
		Storage: taskStorage, ProjectStorage: projStorage, Publisher: pub,
		AuditService: auditstorage.NewMongoStorage(ses, log), Logger: log,
	})
	if err != nil {
		return nil, fmt.Errorf("tier prediction task service: %w", err)
	}
	comments, err := tasksvc.NewCommentService(tasksvc.CommentConfig{
		Storage: taskstore.NewCommentMongoStorage(ses, log), TaskStorage: taskStorage, Publisher: pub, Logger: log,
	})
	if err != nil {
		return nil, fmt.Errorf("tier prediction comment service: %w", err)
	}
	store := tierpredict.NewMongoStore(ses)
	if err = store.EnsureIndexes(ctx); err != nil {
		return nil, err
	}
	tierpredict.Register(w,
		&tierpredict.Predictor{Tiers: tiers, Tasks: tasks, Store: store, LLM: llmClient, Log: log.Named("tierpredict")},
		&tierpredict.Accepter{Tiers: tiers, Tasks: tasks, Store: store, Notes: tierNoter{comments: comments}, Log: log.Named("tierpredict")},
	)
	log.Info("tier prediction registered", zap.String("model", tierpredict.Model))
	return func() {
		if cerr := llmClient.Close(); cerr != nil {
			log.Debug("close tier prediction LLM client", zap.Error(cerr))
		}
	}, nil
}
