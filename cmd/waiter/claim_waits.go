package main

import (
	"fmt"

	"go.uber.org/zap"

	eventstore "iamhero.dev/internal/agentevent/storage"
	msgsvc "iamhero.dev/internal/agentmsg/service"
	msgstore "iamhero.dev/internal/agentmsg/storage"
	auditstorage "iamhero.dev/internal/audit/storage"
	epicqasvc "iamhero.dev/internal/epicqa/service"
	epicqastore "iamhero.dev/internal/epicqa/storage"
	"iamhero.dev/internal/event"
	"iamhero.dev/internal/orchestrator/claimwaits"
	orchstore "iamhero.dev/internal/orchestrator/storage"
	projectstore "iamhero.dev/internal/project/storage"
	tasksvc "iamhero.dev/internal/task/service"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/mg"
)

// newClaimWaits builds what frees urgent tasks whose claim only waits. The holder is told
// through its inbox that the claim is gone.
func newClaimWaits(ses *mg.Session, projects *projectstore.MongoStorage, pub event.Publisher, log *zap.Logger) (*claimwaits.Releaser, error) {
	log = log.Named("claimwaits")
	store, sessions := taskstore.NewMongoStorage(ses, log), eventstore.NewMongoStorage(ses)
	inbox, err := msgsvc.New(msgsvc.Config{Storage: msgstore.New(ses), Tasks: store, Logger: log, Sessions: sessions, Intervals: sessions})
	if err != nil {
		return nil, fmt.Errorf("inbox for released claims: %w", err)
	}
	tasks, err := tasksvc.New(tasksvc.Config{EpicGate: &epicqasvc.Gate{Records: epicqastore.New(ses), Tasks: store}, Storage: store, ProjectStorage: projects, Publisher: pub, Watcher: inbox, AuditService: auditstorage.NewMongoStorage(ses, log), Logger: log})
	if err != nil {
		return nil, fmt.Errorf("tasks of released claims: %w", err)
	}
	comments, err := tasksvc.NewCommentService(tasksvc.CommentConfig{Storage: taskstore.NewCommentMongoStorage(ses, log), TaskStorage: store, Publisher: pub, Logger: log})
	if err != nil {
		return nil, fmt.Errorf("comments on released claims: %w", err)
	}
	return &claimwaits.Releaser{Store: store, Holders: orchstore.NewEvents(ses), Tasks: tasks, Comments: comments, Bindings: sessions, Log: log}, nil
}
