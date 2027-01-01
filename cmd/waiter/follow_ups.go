package main

import (
	"context"
	"fmt"

	"github.com/redis/go-redis/v9"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	auditstorage "iamhero.dev/internal/audit/storage"
	epicqasvc "iamhero.dev/internal/epicqa/service"
	epicqastore "iamhero.dev/internal/epicqa/storage"
	"iamhero.dev/internal/event"
	projectstore "iamhero.dev/internal/project/storage"
	"iamhero.dev/internal/reaction"
	reactionwire "iamhero.dev/internal/reaction/wire"
	tasksvc "iamhero.dev/internal/task/service"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/mg"
)

// registerSweep has the parts of the sweep run every few minutes. Its schedule is there whatever is switched
// off: a check of a runner needs neither the test train nor the GitHub App, and its
// follow-ups may still have to be filed.
func registerSweep(ctx context.Context, w worker.Worker, tc client.Client, cfg *config.Config, parts reaction.Sweeper) error {
	sweep := &reaction.Sweeper{Lost: parts.Lost, Resume: parts.Resume, File: parts.File, Return: parts.Return}
	sweep.Register(w)
	return reaction.EnsurePlanSweep(ctx, tc, cfg.Temporal.TaskQueue)
}

// sweepFollowUps is the sweep of a waiter without the GitHub App: it only files the
// follow-ups of stored reviews.
func sweepFollowUps(w worker.Worker, tc client.Client, cfg *config.Config, ses *mg.Session, rdb *redis.Client, tasks *taskstore.MongoStorage,
	projects *projectstore.MongoStorage, pub event.Publisher, log *zap.Logger,
) error {
	svc, err := tasksvc.New(tasksvc.Config{
		EpicGate: &epicqasvc.Gate{Records: epicqastore.New(ses), Tasks: tasks},
		Storage:  tasks, ProjectStorage: projects, Publisher: pub, AuditService: auditstorage.NewMongoStorage(ses, log), Logger: log,
	})
	if err != nil {
		return fmt.Errorf("task service of the follow-ups: %w", err)
	}
	comments, err := tasksvc.NewCommentService(tasksvc.CommentConfig{Storage: taskstore.NewCommentMongoStorage(ses, log), TaskStorage: tasks, Publisher: pub, Logger: log})
	if err != nil {
		return fmt.Errorf("comment service of the follow-ups: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), startupTimeout)
	defer cancel()
	return registerSweep(ctx, w, tc, cfg, reaction.Sweeper{File: reactionwire.NewChecks(ses, svc, comments, rdb, cfg.App.BaseURL, log).FilePending,
		Return: returnBacks(ses, svc, comments, nil, log)})
}
