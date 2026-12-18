// Package apps — hub_domains_agent.go contains agent and thought domain
// initialization. Extracted from hub_domains.go to keep files
// under the 255-line limit.
package apps

import (
	"context"
	"fmt"

	"go.uber.org/zap"

	"iamhero.dev/internal/agent"
	agentsvc "iamhero.dev/internal/agent/service"
	agentstore "iamhero.dev/internal/agent/storage"
	"iamhero.dev/internal/event"
	"iamhero.dev/internal/project"
	"iamhero.dev/internal/task"
	thoughtsvc "iamhero.dev/internal/thought/service"
	thoughtstore "iamhero.dev/internal/thought/storage"
	"iamhero.dev/pkg/mg"
)

// agentResult holds the outputs of agent domain initialization. Planning and
// plan review are filled in by NewHub after their own wiring, because they
// need the Temporal client.
type agentResult struct {
	staleDetection agent.StaleDetectionService
	planningSvc    agent.PlanningService   // nil when Temporal not configured
	planReviewSvc  agent.PlanReviewService // nil when plan storage not configured
}

// wireAgentDomain initializes the agent action storage/service (the audit
// trail of agent operations) and the stale-task detection service.
func wireAgentDomain(
	startupCtx context.Context,
	mongoSession *mg.Session,
	publisher event.Publisher,
	taskStorage task.Storage,
	projectStorage project.Storage,
	log *zap.Logger,
) (*agentResult, error) {
	agentStorage := agentstore.NewMongoStorage(mongoSession, log)
	if err := agentStorage.EnsureIndexes(startupCtx); err != nil {
		return nil, fmt.Errorf("ensure agent action indexes: %w", err)
	}

	actionSvc, err := agentsvc.New(agentsvc.Config{
		Storage:   agentStorage,
		Publisher: publisher,
		Logger:    log,
	})
	if err != nil {
		return nil, fmt.Errorf("init agent action service: %w", err)
	}

	// Stale detection service — runs independently of LLM availability.
	staleSvc := agentsvc.NewStaleDetectionService(agentsvc.StaleDetectionConfig{
		TaskStorage:    taskStorage,
		ProjectStorage: projectStorage,
		ActionService:  actionSvc,
		Publisher:      publisher,
		Logger:         log,
	})

	return &agentResult{staleDetection: staleSvc}, nil
}

// wireThoughtDomain initializes the thought MongoDB storage and service.
// Returns the service for the inbox, which stores items as thoughts.
func wireThoughtDomain(
	startupCtx context.Context,
	mongoSession *mg.Session,
	publisher event.Publisher,
	log *zap.Logger,
) (*thoughtsvc.ThoughtService, error) {
	thoughtStorage := thoughtstore.NewMongoStorage(mongoSession, log)
	if err := thoughtStorage.EnsureIndexes(startupCtx); err != nil {
		return nil, fmt.Errorf("ensure thought indexes: %w", err)
	}

	svc, err := thoughtsvc.New(thoughtsvc.Config{
		Storage:   thoughtStorage,
		Publisher: publisher,
		Logger:    log,
	})
	if err != nil {
		return nil, fmt.Errorf("init thought service: %w", err)
	}
	return svc, nil
}
