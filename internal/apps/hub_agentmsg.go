package apps

import (
	"context"
	"fmt"

	"go.uber.org/zap"

	eventstore "iamhero.dev/internal/agentevent/storage"
	agentmsgsvc "iamhero.dev/internal/agentmsg/service"
	agentmsgstore "iamhero.dev/internal/agentmsg/storage"
	"iamhero.dev/internal/audit"
	epicqasvc "iamhero.dev/internal/epicqa/service"
	epicqastore "iamhero.dev/internal/epicqa/storage"
	"iamhero.dev/internal/event"
	"iamhero.dev/internal/project"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/endcause"
	tasksvc "iamhero.dev/internal/task/service"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/mg"
)

// wireAgentInbox creates the agent inbox (HERO-89): task changes queue
// messages for the agent holding the task. It reads tasks through the task
// storage, so tenant and token areas apply to every read.
func wireAgentInbox(ctx context.Context, ses *mg.Session, tasks *taskstore.MongoStorage, log *zap.Logger) (*agentmsgsvc.Service, error) {
	store := agentmsgstore.New(ses)
	if err := store.EnsureIndexes(ctx); err != nil {
		return nil, err
	}
	svc, err := agentmsgsvc.New(agentmsgsvc.Config{Storage: store, Tasks: tasks, Logger: log.Named("agentmsg"),
		// A storage handle only (no indexes here): wireAgentEvents owns agent_sessions.
		Sessions: eventstore.NewMongoStorage(ses), Intervals: eventstore.NewMongoStorage(ses), Assignments: tasks,
	})
	if err != nil {
		return nil, fmt.Errorf("init agent inbox: %w", err)
	}
	return svc, nil
}

// wireTaskService creates the task service with its description history
// and the agent inbox as watcher.
func wireTaskService(ctx context.Context, ses *mg.Session, tasks *taskstore.MongoStorage, projects project.Storage,
	publisher event.Publisher, auditSvc audit.Service, inbox task.Watcher, log *zap.Logger,
) (*tasksvc.TaskService, error) {
	descHistory := taskstore.NewDescriptionHistoryMongoStorage(ses)
	if err := descHistory.EnsureIndexes(ctx); err != nil {
		return nil, fmt.Errorf("ensure description history indexes: %w", err)
	}
	svc, err := tasksvc.New(tasksvc.Config{
		EpicGate: &epicqasvc.Gate{Records: epicqastore.New(ses), Tasks: tasks},
		Storage:  tasks, ProjectStorage: projects, Publisher: publisher, AuditService: auditSvc,
		Logger: log, DescriptionHistory: descHistory, Watcher: inbox,
	})
	if err != nil {
		return nil, fmt.Errorf("init task service: %w", err)
	}
	return svc, nil
}

// messageHold is how task hand-offs look at the message of an ended assignment.
func messageHold(ses *mg.Session) task.MessageHold {
	return endcause.Hold{Messages: agentmsgstore.New(ses)}
}
