package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agent"
	agentmocks "iamhero.dev/internal/agent/mocks"
	"iamhero.dev/internal/agent/model"
	eventmocks "iamhero.dev/internal/event/mocks"
)

const testTenantID = "tenant-1"

func newTestService(t *testing.T) (*AgentActionService, *agentmocks.Storage, *eventmocks.Publisher) {
	t.Helper()
	storage := agentmocks.NewStorage(t)
	publisher := eventmocks.NewPublisher(t)
	svc, err := New(Config{
		Storage:   storage,
		Publisher: publisher,
		Logger:    zap.NewNop(),
	})
	require.NoError(t, err)
	return svc, storage, publisher
}

func TestAgentActionService_StartAction_Success(t *testing.T) {
	svc, storage, publisher := newTestService(t)
	ctx := context.Background()

	projectID := bson.NewObjectID()
	storage.EXPECT().Create(ctx, mock.AnythingOfType("*model.AgentAction")).
		Run(func(_ context.Context, a *model.AgentAction) {
			a.ID = bson.NewObjectID()
		}).
		Return(nil)
	publisher.EXPECT().Publish(ctx, mock.Anything).Return(nil)

	result, err := svc.StartAction(ctx, &agent.StartInput{
		TenantID:    testTenantID,
		ProjectID:   projectID.Hex(),
		ActionType:  model.ActionSuggestion,
		AgentName:   "thinker",
		TriggerType: "user",
		TriggerID:   "req-1",
	})
	require.NoError(t, err)
	require.Equal(t, model.StatusRunning, result.Status)
	require.Equal(t, model.ActionSuggestion, result.ActionType)
	require.Equal(t, "thinker", result.AgentName)
	require.Equal(t, testTenantID, result.TenantID)
}

func TestAgentActionService_StartAction_EmptyTenantID(t *testing.T) {
	svc, _, _ := newTestService(t)

	_, err := svc.StartAction(context.Background(), &agent.StartInput{
		TenantID:   "",
		ProjectID:  bson.NewObjectID().Hex(),
		ActionType: model.ActionSuggestion,
		AgentName:  "thinker",
	})
	require.ErrorIs(t, err, agent.ErrTenantIDReq)
}

func TestAgentActionService_StartAction_EmptyAgentName(t *testing.T) {
	svc, _, _ := newTestService(t)

	_, err := svc.StartAction(context.Background(), &agent.StartInput{
		TenantID:   testTenantID,
		ProjectID:  bson.NewObjectID().Hex(),
		ActionType: model.ActionSuggestion,
		AgentName:  "",
	})
	require.ErrorIs(t, err, agent.ErrAgentNameReq)
}

func TestAgentActionService_StartAction_InvalidActionType(t *testing.T) {
	svc, _, _ := newTestService(t)

	_, err := svc.StartAction(context.Background(), &agent.StartInput{
		TenantID:   testTenantID,
		ProjectID:  bson.NewObjectID().Hex(),
		ActionType: "invalid",
		AgentName:  "thinker",
	})
	require.ErrorIs(t, err, agent.ErrInvalidActionType)
}

func TestAgentActionService_StartAction_InvalidProjectID(t *testing.T) {
	svc, _, _ := newTestService(t)

	_, err := svc.StartAction(context.Background(), &agent.StartInput{
		TenantID:   testTenantID,
		ProjectID:  "bad-id",
		ActionType: model.ActionSuggestion,
		AgentName:  "thinker",
	})
	require.ErrorIs(t, err, agent.ErrInvalidProjectID)
}

func TestAgentActionService_CompleteAction_Success(t *testing.T) {
	svc, storage, publisher := newTestService(t)
	ctx := context.Background()

	existingID := bson.NewObjectID()
	existing := &model.AgentAction{
		ID:       existingID,
		TenantID: testTenantID,
		Status:   model.StatusRunning,
	}

	storage.EXPECT().FindByID(ctx, existingID).Return(existing, nil)
	storage.EXPECT().UpdateStatus(ctx, mock.AnythingOfType("*model.AgentAction")).Return(nil)
	publisher.EXPECT().Publish(ctx, mock.Anything).Return(nil)

	result, err := svc.CompleteAction(ctx, &agent.CompleteInput{
		TenantID: testTenantID,
		ID:       existingID.Hex(),
		Status:   model.StatusSuccess,
		Summary:  "analyzed 42 files",
	})
	require.NoError(t, err)
	require.Equal(t, model.StatusSuccess, result.Status)
	require.NotNil(t, result.CompletedAt)
	require.Equal(t, "analyzed 42 files", result.Summary)
}

func TestAgentActionService_CompleteAction_Failure(t *testing.T) {
	svc, storage, publisher := newTestService(t)
	ctx := context.Background()

	existingID := bson.NewObjectID()
	existing := &model.AgentAction{
		ID:       existingID,
		TenantID: testTenantID,
		Status:   model.StatusRunning,
	}

	storage.EXPECT().FindByID(ctx, existingID).Return(existing, nil)
	storage.EXPECT().UpdateStatus(ctx, mock.AnythingOfType("*model.AgentAction")).Return(nil)
	publisher.EXPECT().Publish(ctx, mock.Anything).Return(nil)

	result, err := svc.CompleteAction(ctx, &agent.CompleteInput{
		TenantID: testTenantID,
		ID:       existingID.Hex(),
		Status:   model.StatusFailure,
		Summary:  "timeout occurred",
	})
	require.NoError(t, err)
	require.Equal(t, model.StatusFailure, result.Status)
}

func TestAgentActionService_CompleteAction_InvalidStatus(t *testing.T) {
	svc, _, _ := newTestService(t)

	_, err := svc.CompleteAction(context.Background(), &agent.CompleteInput{
		TenantID: testTenantID,
		ID:       bson.NewObjectID().Hex(),
		Status:   "banana",
	})
	require.ErrorIs(t, err, agent.ErrInvalidStatus)
}

func TestAgentActionService_CompleteAction_RunningStatus(t *testing.T) {
	svc, _, _ := newTestService(t)

	_, err := svc.CompleteAction(context.Background(), &agent.CompleteInput{
		TenantID: testTenantID,
		ID:       bson.NewObjectID().Hex(),
		Status:   model.StatusRunning,
	})
	require.ErrorIs(t, err, agent.ErrInvalidStatus)
}

func TestAgentActionService_CompleteAction_InvalidID(t *testing.T) {
	svc, _, _ := newTestService(t)

	_, err := svc.CompleteAction(context.Background(), &agent.CompleteInput{
		TenantID: testTenantID,
		ID:       "bad-hex",
		Status:   model.StatusSuccess,
	})
	require.ErrorIs(t, err, agent.ErrInvalidID)
}

func TestNew_ValidatesConfig(t *testing.T) {
	_, err := New(Config{Storage: nil, Publisher: nil, Logger: nil})
	require.Error(t, err)
	require.Contains(t, err.Error(), "Storage is required")
}
