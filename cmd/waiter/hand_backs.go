package main

import (
	"fmt"

	tokenstore "iamhero.dev/internal/apitoken/storage"

	"go.uber.org/zap"

	eventsvc "iamhero.dev/internal/agentevent/service"
	eventstore "iamhero.dev/internal/agentevent/storage"
	agentmsgsvc "iamhero.dev/internal/agentmsg/service"
	agentmsgstore "iamhero.dev/internal/agentmsg/storage"
	auditstorage "iamhero.dev/internal/audit/storage"
	epicqasvc "iamhero.dev/internal/epicqa/service"
	epicqastore "iamhero.dev/internal/epicqa/storage"
	"iamhero.dev/internal/event"
	"iamhero.dev/internal/orchestrator/handout"
	projectstore "iamhero.dev/internal/project/storage"
	runnerstore "iamhero.dev/internal/runner/storage"
	"iamhero.dev/internal/task/endcause"
	tasksvc "iamhero.dev/internal/task/service"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/mg"
)

// newHandOuts builds what gives sessions the tasks that a review sent back: the same
// assignments, message queue and sessions list as the hub's. Storage handles only.
func newHandOuts(ses *mg.Session, projects *projectstore.MongoStorage, pub event.Publisher, log *zap.Logger) (*handout.Hands, error) {
	tasks, written := taskstore.NewMongoStorage(ses, log), taskstore.NewCommentMongoStorage(ses, log)
	service, err := tasksvc.New(tasksvc.Config{EpicGate: &epicqasvc.Gate{Records: epicqastore.New(ses), Tasks: tasks}, Storage: tasks, ProjectStorage: projects, Publisher: pub, AuditService: auditstorage.NewMongoStorage(ses, log), Logger: log})
	if err != nil {
		return nil, fmt.Errorf("tasks to hand out: %w", err)
	}
	comments, err := tasksvc.NewCommentService(tasksvc.CommentConfig{Storage: written, TaskStorage: tasks, Publisher: pub, Logger: log})
	if err != nil {
		return nil, fmt.Errorf("comments of what is handed out: %w", err)
	}
	events, messages := eventstore.NewMongoStorage(ses), agentmsgstore.New(ses)
	list, err := eventsvc.NewSessionList(events, nil)
	if err != nil {
		return nil, fmt.Errorf("sessions to hand out to: %w", err)
	}
	inbox, err := agentmsgsvc.New(agentmsgsvc.Config{Storage: messages, Tasks: tasks, Logger: log, Sessions: events})
	if err != nil {
		return nil, fmt.Errorf("messages of what is handed out: %w", err)
	}
	return &handout.Hands{
		Sessions: list.WithProjects(events, log).WithKeys(tokenstore.NewMongoStorage(ses).KeyRights), Limits: runnerstore.NewRunStorage(ses), Assignments: tasksvc.NewHandoffService(tasks, written, pub, endcause.Hold{Messages: messages}, log),
		Messages: inbox, Stored: messages, Hold: endcause.Hold{Messages: messages}, Tasks: service, Comments: comments, Logger: log,
	}, nil
}
