// Package main — planning.go wires planning activities for the Temporal worker.
// Creates the LLM client, task/project services, and registers activities.
package main

import (
	"context"
	"fmt"

	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	agentstore "iamhero.dev/internal/agent/storage"
	planningacts "iamhero.dev/internal/agent/temporal/activities"
	"iamhero.dev/internal/apps/config"
	auditstorage "iamhero.dev/internal/audit/storage"
	billingsvc "iamhero.dev/internal/billing/service"
	billingstore "iamhero.dev/internal/billing/storage"
	"iamhero.dev/internal/event"
	"iamhero.dev/internal/llm"
	anthropicclient "iamhero.dev/internal/llm/anthropic"
	fallbackclient "iamhero.dev/internal/llm/fallback"
	openaiclient "iamhero.dev/internal/llm/openai"
	projectsvc "iamhero.dev/internal/project/service"
	projectstore "iamhero.dev/internal/project/storage"
	tasksvc "iamhero.dev/internal/task/service"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/mg"
)

// wirePlanningActivities creates all dependencies for planning activities
// and registers them on the Temporal worker. Returns a cleanup function.
func wirePlanningActivities(
	ctx context.Context,
	w worker.Worker,
	cfg *config.Config,
	mongoSession *mg.Session,
	taskStorage *taskstore.MongoStorage,
	projStorage *projectstore.MongoStorage,
	publisher event.Publisher,
	log *zap.Logger,
) (func(), error) {
	llmClient := buildWaiterLLMClient(cfg.LLM, log)
	if llmClient == nil {
		log.Info("planning activities disabled (no LLM client)")
		return func() {}, nil
	}

	// Task service — needed by gather context activity.
	auditStorage := auditstorage.NewMongoStorage(mongoSession, log)
	tSvc, err := tasksvc.New(tasksvc.Config{
		Storage:        taskStorage,
		ProjectStorage: projStorage,
		Publisher:      publisher,
		AuditService:   auditStorage,
		Logger:         log,
	})
	if err != nil {
		return nil, fmt.Errorf("init task service for planning: %w", err)
	}

	// Billing service — the project service requires a BillingChecker even
	// though planning only reads project metadata.
	billSvc, err := billingsvc.New(billingsvc.Config{
		Storage:        billingstore.NewMongoStorage(mongoSession, log),
		ProjectStorage: projStorage,
		Logger:         log,
		Publisher:      publisher,
	})
	if err != nil {
		return nil, fmt.Errorf("init billing service for planning: %w", err)
	}

	// Project service — needed for project metadata.
	pSvc, err := projectsvc.New(projectsvc.Config{
		Storage:        projStorage,
		TaskStorage:    taskStorage,
		Logger:         log,
		Publisher:      publisher,
		BillingChecker: billSvc,
	})
	if err != nil {
		return nil, fmt.Errorf("init project service for planning: %w", err)
	}

	// Planning-specific storage.
	planStorage := agentstore.NewPlanMongoStorage(mongoSession, log)
	if idxErr := planStorage.EnsureIndexes(ctx); idxErr != nil {
		return nil, fmt.Errorf("ensure plan indexes: %w", idxErr)
	}

	runStorage := agentstore.NewPlanningRunMongoStorage(mongoSession, log)

	acts, err := planningacts.NewPlanningActivities(planningacts.PlanningActivitiesConfig{
		TaskService:    tSvc,
		ProjectService: pSvc,
		LLMClient:      llmClient,
		PlanStorage:    planStorage,
		RunStorage:     runStorage,
		Publisher:      publisher,
		Logger:         log,
	})
	if err != nil {
		return nil, fmt.Errorf("init planning activities: %w", err)
	}
	acts.Register(w)

	log.Info("planning activities registered")
	return func() {
		if closeErr := llmClient.Close(); closeErr != nil {
			log.Error("failed to close LLM client", zap.Error(closeErr))
		}
	}, nil
}

// buildWaiterLLMClient creates an LLM client from config, matching hub logic.
func buildWaiterLLMClient(cfg config.LLMConfig, log *zap.Logger) llm.Client {
	if cfg.AnthropicKey == "" && cfg.OpenAIKey == "" {
		return nil
	}
	if cfg.AnthropicKey != "" && cfg.OpenAIKey != "" {
		anth := anthropicclient.New(cfg.AnthropicKey, log)
		oai := openaiclient.New(cfg.OpenAIKey, log)
		var primary, secondary llm.Client
		if cfg.Provider == "openai" {
			primary, secondary = oai, anth
		} else {
			primary, secondary = anth, oai
		}
		return fallbackclient.New(primary, secondary, log)
	}
	if cfg.AnthropicKey != "" {
		return anthropicclient.New(cfg.AnthropicKey, log)
	}
	return openaiclient.New(cfg.OpenAIKey, log)
}
