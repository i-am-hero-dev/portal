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
	epicqasvc "iamhero.dev/internal/epicqa/service"
	epicqastore "iamhero.dev/internal/epicqa/storage"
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
		EpicGate:       &epicqasvc.Gate{Records: epicqastore.New(mongoSession), Tasks: taskStorage},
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
	billSvc, err := newPlans(mongoSession, projStorage, publisher, log)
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

// buildWaiterLLMClient creates an LLM client from config; nil without a key.
func buildWaiterLLMClient(cfg config.LLMConfig, log *zap.Logger) llm.Client {
	if cfg.AnthropicKey == "" && cfg.OpenAIKey == "" {
		return nil
	}
	if cfg.AnthropicKey != "" && cfg.OpenAIKey != "" {
		anth := llm.NewLogged(anthropicclient.New(cfg.AnthropicKey, log), "anthropic", log)
		oai := llm.NewLogged(openaiclient.New(cfg.OpenAIKey, log), "openai", log)
		var primary, secondary llm.Client
		if cfg.Provider == "openai" {
			primary, secondary = oai, anth
		} else {
			primary, secondary = anth, oai
		}
		return fallbackclient.New(primary, secondary, log)
	}
	if cfg.AnthropicKey != "" {
		return llm.NewLogged(anthropicclient.New(cfg.AnthropicKey, log), "anthropic", log)
	}
	return llm.NewLogged(openaiclient.New(cfg.OpenAIKey, log), "openai", log)
}
