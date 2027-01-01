package main

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	eventstore "iamhero.dev/internal/agentevent/storage"
	msgsvc "iamhero.dev/internal/agentmsg/service"
	msgstore "iamhero.dev/internal/agentmsg/storage"
	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/event"
	githubapp "iamhero.dev/internal/github"
	"iamhero.dev/internal/publish"
	taskmodel "iamhero.dev/internal/task/model"
	tasksvc "iamhero.dev/internal/task/service"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/mg"
)

// registerPublish registers the release of libraries. The workflow is registered
// also without a library, so one that runs can end when the list was emptied.
func registerPublish(w worker.Worker, cfg *config.Config, ses *mg.Session, app *githubapp.AppClient, tasks *tasksvc.TaskService, store *taskstore.MongoStorage, pub event.Publisher, log *zap.Logger) error {
	libs, err := cfg.GitHubApp.LibraryList()
	if err != nil {
		return err
	}
	// With the inbox the session that works on the task hears how it ended.
	events := eventstore.NewMongoStorage(ses)
	inbox, err := msgsvc.New(msgsvc.Config{Storage: msgstore.New(ses), Tasks: store, Logger: log.Named("agentmsg"), Sessions: events, Intervals: events})
	if err != nil {
		return fmt.Errorf("publish agent inbox: %w", err)
	}
	verdicts := taskstore.NewCommentMongoStorage(ses, log)
	comments, err := tasksvc.NewCommentService(tasksvc.CommentConfig{Storage: verdicts, TaskStorage: store, Publisher: pub, Watcher: inbox, Logger: log})
	if err != nil {
		return fmt.Errorf("publish comment service: %w", err)
	}
	publish.Register(w, &publish.Activity{
		Libraries: publish.Libraries(libs), GitHub: githubapp.PublishAPI{App: app},
		Tasks: publishTasks{tasks, comments}, Verdicts: verdicts, Log: log.Named("publish"),
	})
	log.Info("publishing of libraries registered", zap.Int("libraries", len(libs)))
	return nil
}

type publishTasks struct {
	tasks    *tasksvc.TaskService
	comments *tasksvc.CommentServiceImpl
}

func (p publishTasks) GetByID(ctx context.Context, id string) (*taskmodel.Task, error) {
	return p.tasks.GetByID(ctx, id)
}

func (p publishTasks) Comment(ctx context.Context, id bson.ObjectID, taskID, body, kind string) error {
	_, err := p.comments.CreateWithID(ctx, id, taskID, body, kind)
	return err
}
