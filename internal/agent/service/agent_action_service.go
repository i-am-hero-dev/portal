package service

import (
	"context"
	"fmt"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agent"
	"iamhero.dev/internal/agent/model"
	"iamhero.dev/internal/event"
	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/utc"
)

var _ agent.Service = (*AgentActionService)(nil)

// AgentActionService implements agent.Service.
type AgentActionService struct {
	storage   agent.Storage
	publisher event.Publisher
	log       *zap.Logger
}

// StartAction creates a new agent action with status=running, stores it in
// MongoDB, and publishes an agent.action.started event for Neo4j sync.
func (s *AgentActionService) StartAction(ctx context.Context, input *agent.StartInput) (*model.AgentAction, error) {
	if strings.TrimSpace(input.TenantID) == "" {
		return nil, agent.ErrTenantIDReq
	}
	if strings.TrimSpace(input.AgentName) == "" {
		return nil, agent.ErrAgentNameReq
	}
	if !model.IsValidActionType(input.ActionType) {
		return nil, agent.ErrInvalidActionType
	}

	projectOID, err := bson.ObjectIDFromHex(input.ProjectID)
	if err != nil {
		return nil, agent.ErrInvalidProjectID
	}

	action := &model.AgentAction{
		TenantID:    input.TenantID,
		ProjectID:   projectOID,
		ActionType:  input.ActionType,
		AgentName:   strings.TrimSpace(input.AgentName),
		StartedAt:   utc.Now(),
		Status:      model.StatusRunning,
		TriggerType: input.TriggerType,
		TriggerID:   input.TriggerID,
	}

	if err := s.storage.Create(ctx, action); err != nil {
		return nil, fmt.Errorf("create agent action: %w", err)
	}

	logctx.L(ctx, s.log).Info("agent action started",
		zap.String("id", action.ID.Hex()),
		zap.String("agentName", action.AgentName),
		zap.String("actionType", string(action.ActionType)),
	)
	s.publishEvent(ctx, "agent.action.started", input.TenantID, action)
	return action, nil
}

// CompleteAction updates an agent action's status to success or failure,
// sets the completedAt timestamp and summary, and publishes an
// agent.action.completed event.
func (s *AgentActionService) CompleteAction(ctx context.Context, input *agent.CompleteInput) (*model.AgentAction, error) {
	if strings.TrimSpace(input.TenantID) == "" {
		return nil, agent.ErrTenantIDReq
	}
	if !model.IsValidCompletionStatus(input.Status) {
		return nil, agent.ErrInvalidStatus
	}

	oid, err := bson.ObjectIDFromHex(input.ID)
	if err != nil {
		return nil, agent.ErrInvalidID
	}

	action, err := s.storage.FindByID(ctx, oid)
	if err != nil {
		return nil, err
	}

	now := utc.Now()
	action.Status = input.Status
	action.CompletedAt = &now
	action.Summary = input.Summary

	if err := s.storage.UpdateStatus(ctx, action); err != nil {
		return nil, fmt.Errorf("complete agent action: %w", err)
	}

	logctx.L(ctx, s.log).Info("agent action completed",
		zap.String("id", action.ID.Hex()),
		zap.String("status", string(action.Status)),
	)
	s.publishEvent(ctx, "agent.action.completed", input.TenantID, action)
	return action, nil
}

// RecordDecision records a user's decision on an agent action's suggestion.
// The action must be completed (success) before a decision can be recorded.
func (s *AgentActionService) RecordDecision(ctx context.Context, input *agent.DecisionInput) (*model.AgentAction, error) {
	if strings.TrimSpace(input.TenantID) == "" {
		return nil, agent.ErrTenantIDReq
	}
	if !model.IsValidUserDecision(input.Decision) {
		return nil, agent.ErrInvalidDecision
	}

	oid, err := bson.ObjectIDFromHex(input.ID)
	if err != nil {
		return nil, agent.ErrInvalidID
	}

	action, err := s.storage.FindByID(ctx, oid)
	if err != nil {
		return nil, err
	}

	if action.Status != model.StatusSuccess {
		return nil, agent.ErrDecisionRequiresSuccess
	}

	now := utc.Now()
	action.UserDecision = input.Decision
	action.DecisionAt = &now

	if err := s.storage.UpdateDecision(ctx, action); err != nil {
		return nil, fmt.Errorf("record decision: %w", err)
	}

	logctx.L(ctx, s.log).Info("agent decision recorded",
		zap.String("id", action.ID.Hex()),
		zap.String("decision", string(action.UserDecision)),
	)
	s.publishEvent(ctx, "agent.decision.recorded", input.TenantID, action)
	return action, nil
}

// GetMetrics returns aggregated action metrics for a project. Delegates to the
// storage layer which uses a MongoDB aggregation pipeline for efficiency.
func (s *AgentActionService) GetMetrics(ctx context.Context, projectID string) (*model.ActionMetrics, error) {
	projectOID, err := bson.ObjectIDFromHex(projectID)
	if err != nil {
		return nil, agent.ErrInvalidProjectID
	}

	metrics, err := s.storage.GetMetrics(ctx, projectOID)
	if err != nil {
		return nil, fmt.Errorf("get agent metrics: %w", err)
	}
	return metrics, nil
}

// publishEvent creates and publishes a domain event, logging on failure.
func (s *AgentActionService) publishEvent(ctx context.Context, eventType, tenantID string, data any) {
	evt, err := eventmodel.NewEvent(eventType, tenantID, "agent-action-service", data)
	if err != nil {
		logctx.L(ctx, s.log).Error("create event", zap.Error(err), zap.String("type", eventType))
		return
	}
	if err := s.publisher.Publish(ctx, evt); err != nil {
		logctx.L(ctx, s.log).Warn("failed to publish event", zap.Error(err), zap.String("type", eventType))
	}
}
