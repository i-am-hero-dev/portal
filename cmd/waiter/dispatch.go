package main

import (
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	eventsvc "iamhero.dev/internal/agentevent/service"
	eventstore "iamhero.dev/internal/agentevent/storage"
	agentmsgsvc "iamhero.dev/internal/agentmsg/service"
	agentmsgstore "iamhero.dev/internal/agentmsg/storage"
	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/dispatch"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/mg"
)

func wireDispatch(w worker.Worker, c client.Client, cfg *config.Config, mongo *mg.Session, tasks *taskstore.MongoStorage, log *zap.Logger) error {
	if cfg.LLM.AnthropicKey == "" {
		return nil
	}
	events := eventstore.NewMongoStorage(mongo)
	sessions, err := eventsvc.NewSessionList(events, nil)
	if err != nil {
		return err
	}
	sessions.WithProjects(events, log)
	inbox, err := agentmsgsvc.New(agentmsgsvc.Config{
		Storage: agentmsgstore.New(mongo), Tasks: tasks, Logger: log, Sessions: events, Intervals: events,
	})
	if err != nil {
		return err
	}
	planner, err := dispatch.New(dispatch.Config{
		Messages: dispatch.NewAPIClient(cfg.LLM.AnthropicKey), Sessions: sessions, Sender: inbox, Logger: log.Named("dispatch"),
	})
	if err != nil {
		return err
	}
	dispatch.Register(w, planner, inbox, dispatch.NewJobs(mongo, c, cfg.Temporal.TaskQueue))
	return nil
}
