package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agent"
	"iamhero.dev/internal/agent/model"
	"iamhero.dev/pkg/utc"
)

func TestAgentActionService_RecordDecision_Approved(t *testing.T) {
	svc, storage, publisher := newTestService(t)
	ctx := context.Background()

	existingID := bson.NewObjectID()
	now := utc.Now()
	existing := &model.AgentAction{
		ID:          existingID,
		TenantID:    testTenantID,
		Status:      model.StatusSuccess,
		CompletedAt: &now,
	}

	storage.EXPECT().FindByID(ctx, existingID).Return(existing, nil)
	storage.EXPECT().UpdateDecision(ctx, mock.AnythingOfType("*model.AgentAction")).Return(nil)
	publisher.EXPECT().Publish(ctx, mock.Anything).Return(nil)

	result, err := svc.RecordDecision(ctx, &agent.DecisionInput{
		TenantID: testTenantID,
		ID:       existingID.Hex(),
		Decision: model.DecisionApproved,
	})
	require.NoError(t, err)
	require.Equal(t, model.DecisionApproved, result.UserDecision)
	require.NotNil(t, result.DecisionAt)
}

func TestAgentActionService_RecordDecision_Dismissed(t *testing.T) {
	svc, storage, publisher := newTestService(t)
	ctx := context.Background()

	existingID := bson.NewObjectID()
	now := utc.Now()
	existing := &model.AgentAction{
		ID:          existingID,
		TenantID:    testTenantID,
		Status:      model.StatusSuccess,
		CompletedAt: &now,
	}

	storage.EXPECT().FindByID(ctx, existingID).Return(existing, nil)
	storage.EXPECT().UpdateDecision(ctx, mock.AnythingOfType("*model.AgentAction")).Return(nil)
	publisher.EXPECT().Publish(ctx, mock.Anything).Return(nil)

	result, err := svc.RecordDecision(ctx, &agent.DecisionInput{
		TenantID: testTenantID,
		ID:       existingID.Hex(),
		Decision: model.DecisionDismissed,
	})
	require.NoError(t, err)
	require.Equal(t, model.DecisionDismissed, result.UserDecision)
}

func TestAgentActionService_RecordDecision_NotCompleted(t *testing.T) {
	svc, storage, _ := newTestService(t)
	ctx := context.Background()

	existingID := bson.NewObjectID()
	existing := &model.AgentAction{
		ID:       existingID,
		TenantID: testTenantID,
		Status:   model.StatusRunning,
	}

	storage.EXPECT().FindByID(ctx, existingID).Return(existing, nil)

	_, err := svc.RecordDecision(ctx, &agent.DecisionInput{
		TenantID: testTenantID,
		ID:       existingID.Hex(),
		Decision: model.DecisionApproved,
	})
	require.ErrorIs(t, err, agent.ErrDecisionRequiresSuccess)
}

func TestAgentActionService_RecordDecision_InvalidDecision(t *testing.T) {
	svc, _, _ := newTestService(t)

	_, err := svc.RecordDecision(context.Background(), &agent.DecisionInput{
		TenantID: testTenantID,
		ID:       bson.NewObjectID().Hex(),
		Decision: "invalid",
	})
	require.ErrorIs(t, err, agent.ErrInvalidDecision)
}

func TestAgentActionService_GetMetrics(t *testing.T) {
	svc, storage, _ := newTestService(t)
	ctx := context.Background()

	projectID := bson.NewObjectID()
	expected := &model.ActionMetrics{
		TotalActions:   4,
		SuccessCount:   3,
		FailureCount:   1,
		AcceptanceRate: 0.666,
		CountByType: map[model.ActionType]int{
			model.ActionSuggestion: 2,
			model.ActionAnalysis:   2,
		},
	}

	storage.EXPECT().GetMetrics(ctx, projectID).Return(expected, nil)

	metrics, err := svc.GetMetrics(ctx, projectID.Hex())
	require.NoError(t, err)
	require.Equal(t, 4, metrics.TotalActions)
	require.Equal(t, 3, metrics.SuccessCount)
	require.Equal(t, 1, metrics.FailureCount)
	require.InDelta(t, 0.666, metrics.AcceptanceRate, 0.01)
}
