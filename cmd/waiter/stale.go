// Package main — stale.go wires the stale detection Temporal workflow, activity,
// and cron schedule. Extracted from main.go to keep it under the 255-line limit.
package main

import (
	"context"
	"fmt"
	"time"

	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	agentsvc "iamhero.dev/internal/agent/service"
	agentstore "iamhero.dev/internal/agent/storage"
	staleactivities "iamhero.dev/internal/agent/temporal/activities"
	staleworkflows "iamhero.dev/internal/agent/temporal/workflows"
	"iamhero.dev/internal/event"
	"iamhero.dev/internal/project"
	"iamhero.dev/internal/task"
	"iamhero.dev/pkg/mg"
)

// wireStaleDetection creates the stale detection activity, registers it on the
// worker, registers the stale detection workflow, and schedules the daily cron.
// Called from main() after all core dependencies are available.
func wireStaleDetection(
	ctx context.Context,
	w worker.Worker,
	c client.Client,
	taskQueue string,
	mongoSession *mg.Session,
	taskStorage task.Storage,
	projectStorage project.Storage,
	publisher event.Publisher,
	log *zap.Logger,
) error {
	// Agent action storage + service — needed for stale detection audit trail.
	agentStorage := agentstore.NewMongoStorage(mongoSession, log)
	if err := agentStorage.EnsureIndexes(ctx); err != nil {
		return fmt.Errorf("ensure agent action indexes: %w", err)
	}

	actionSvc, err := agentsvc.New(agentsvc.Config{
		Storage:   agentStorage,
		Publisher: publisher,
		Logger:    log,
	})
	if err != nil {
		return fmt.Errorf("init agent action service: %w", err)
	}

	// Stale detection service — no LLM required.
	staleSvc := agentsvc.NewStaleDetectionService(agentsvc.StaleDetectionConfig{
		TaskStorage:    taskStorage,
		ProjectStorage: projectStorage,
		ActionService:  actionSvc,
		Publisher:      publisher,
		Logger:         log,
	})

	// Register workflow and activity on the Temporal worker.
	staleWorkflow := &staleworkflows.StaleDetectionWorkflow{}
	staleWorkflow.Register(w)

	staleActs := staleactivities.NewStaleDetectionActivities(staleSvc, log)
	staleActs.Register(w)

	// Schedule daily cron — fixed ID prevents duplicates on waiter restart.
	// Runs at 4 AM, after cache cleanup at 3 AM.
	_, schedErr := c.ExecuteWorkflow(ctx, client.StartWorkflowOptions{
		ID:                       "stale-detection-scheduled",
		TaskQueue:                taskQueue,
		CronSchedule:             "0 4 * * *",
		WorkflowExecutionTimeout: 25 * time.Hour,   // Must exceed cron interval (24h)
		WorkflowRunTimeout:       10 * time.Minute, // Single cron iteration timeout
	}, staleworkflows.StaleDetectionWorkflowName)
	if schedErr != nil {
		log.Warn("failed to schedule stale detection workflow (may already exist)", zap.Error(schedErr))
	} else {
		log.Info("stale detection workflow scheduled (daily at 04:00)")
	}

	return nil
}
