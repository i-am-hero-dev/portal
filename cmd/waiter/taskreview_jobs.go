package main

import (
	"context"
	"fmt"
	"time"

	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/event"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/internal/taskreview"
	thoughtsvc "iamhero.dev/internal/thought/service"
	thoughtstore "iamhero.dev/internal/thought/storage"
	"iamhero.dev/pkg/mg"
)

// wireTaskReviewJobs registers the two scheduled jobs of the review: the second
// look at open tasks after a PRD change (every 15 minutes, a cheap query when
// nothing changed) and the daily note in the owner's inbox.
func wireTaskReviewJobs(w worker.Worker, c client.Client, cfg *config.Config, ses *mg.Session,
	taskStorage *taskstore.MongoStorage, reviewer *taskreview.Reviewer, pub event.Publisher, log *zap.Logger,
) error {
	thoughts, err := thoughtsvc.New(thoughtsvc.Config{Storage: thoughtstore.NewMongoStorage(ses, log), Publisher: pub, Logger: log})
	if err != nil {
		return fmt.Errorf("thought service for the review digest: %w", err)
	}
	taskreview.RegisterScheduled(w,
		&taskreview.Rechecker{Reviewer: reviewer, Store: taskStorage},
		&taskreview.Digest{Store: taskStorage, Inbox: &reviewInbox{thoughts: thoughts, coll: ses.Collection("thoughts")}, Log: log.Named("taskreview")},
	)
	sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return taskreview.EnsureSchedules(sctx, c, cfg.Temporal.TaskQueue)
}
