// Package apps — hub_domains_planning.go wires the autonomous planning domain.
// Extracted to its own file to keep hub_domains_agent.go under 255 lines.
package apps

import (
	"context"
	"fmt"

	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	"iamhero.dev/internal/agent"
	agentsvc "iamhero.dev/internal/agent/service"
	agentstore "iamhero.dev/internal/agent/storage"
	"iamhero.dev/internal/billing"
	"iamhero.dev/internal/entitlements"
	"iamhero.dev/internal/event"
	"iamhero.dev/internal/task"
	"iamhero.dev/pkg/mg"
)

// wirePlanningDomain initializes the planning run storage, tier checker,
// and planning service. Returns nil if dependencies are missing (Temporal
// client or task service not configured) — planning is optional.
func wirePlanningDomain(
	startupCtx context.Context,
	mongoSession *mg.Session,
	billingSvc billing.Service,
	ents entitlements.Checker,
	taskSvc task.Service,
	temporalClient client.Client,
	publisher event.Publisher,
	log *zap.Logger,
) (agent.PlanningService, error) {
	if temporalClient == nil {
		log.Info("planning service disabled (no Temporal client)")
		return nil, nil
	}
	if taskSvc == nil {
		log.Info("planning service disabled (no task service)")
		return nil, nil
	}

	// Planning run storage.
	runStorage := agentstore.NewPlanningRunMongoStorage(mongoSession, log)
	if err := runStorage.EnsureIndexes(startupCtx); err != nil {
		return nil, fmt.Errorf("ensure planning run indexes: %w", err)
	}

	// Tier checker — wraps billing service. Allows planning when billing
	// is not configured (development mode).
	var tierChecker agent.TierChecker = agentsvc.NewBillingTierChecker(billingSvc, log)
	if ents != nil {
		// A planning run is one AI call against the plan (HERO-260).
		tierChecker = quotaPlanning{inner: tierChecker, ents: ents}
	}

	// Planning service.
	svc, err := agentsvc.NewPlanningService(agentsvc.PlanningConfig{
		RunStorage:     runStorage,
		TierChecker:    tierChecker,
		TaskService:    taskSvc,
		TemporalClient: temporalClient,
		Publisher:      publisher,
		Logger:         log,
	})
	if err != nil {
		return nil, fmt.Errorf("init planning service: %w", err)
	}

	log.Info("planning service initialized")
	return svc, nil
}

// wirePlanReviewDomain initializes the plan review service. Returns nil
// if dependencies are missing. Depends on planning domain being wired first.
func wirePlanReviewDomain(
	startupCtx context.Context,
	mongoSession *mg.Session,
	taskSvc task.Service,
	temporalClient client.Client,
	publisher event.Publisher,
	log *zap.Logger,
) (agent.PlanReviewService, error) {
	// Plan review re-triggers planning workflows, so it needs Temporal. Without
	// it the hub must still start — the feature is simply switched off.
	if temporalClient == nil {
		log.Info("plan review service disabled (no Temporal client)")
		return nil, nil
	}
	if taskSvc == nil {
		log.Info("plan review service disabled (no task service)")
		return nil, nil
	}

	runStorage := agentstore.NewPlanningRunMongoStorage(mongoSession, log)
	planStorage := agentstore.NewPlanMongoStorage(mongoSession, log)
	if err := planStorage.EnsureIndexes(startupCtx); err != nil {
		return nil, fmt.Errorf("ensure plan indexes: %w", err)
	}

	svc, err := agentsvc.NewPlanReviewService(agentsvc.PlanReviewConfig{
		PlanStorage:    planStorage,
		RunStorage:     runStorage,
		TaskService:    taskSvc,
		TemporalClient: temporalClient,
		Publisher:      publisher,
		Logger:         log,
	})
	if err != nil {
		return nil, fmt.Errorf("init plan review service: %w", err)
	}

	log.Info("plan review service initialized")
	return svc, nil
}
