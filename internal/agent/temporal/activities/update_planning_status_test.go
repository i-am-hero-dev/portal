package activities

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap/zaptest"

	"iamhero.dev/internal/agent/model"
	eventmodel "iamhero.dev/internal/event/model"
)

// --- inline mocks for update_planning_status tests ---

// mockRunStorageStatus records calls to UpdateStatus and UpdateStatusWithError.
type mockRunStorageStatus struct {
	stubPlanningRunStorage
	updateStatusCalled    bool
	updateStatusErrCalled bool
	lastID                bson.ObjectID
	lastStatus            model.PlanningStatus
	lastErrMsg            string
	returnErr             error
}

func (m *mockRunStorageStatus) UpdateStatus(_ context.Context, id bson.ObjectID, status model.PlanningStatus) error {
	m.updateStatusCalled = true
	m.lastID = id
	m.lastStatus = status
	return m.returnErr
}

func (m *mockRunStorageStatus) UpdateStatusWithError(_ context.Context, id bson.ObjectID, status model.PlanningStatus, errMsg string) error {
	m.updateStatusErrCalled = true
	m.lastID = id
	m.lastStatus = status
	m.lastErrMsg = errMsg
	return m.returnErr
}

// mockPublisherStatus records Publish calls.
type mockPublisherStatus struct {
	publishCalled bool
	lastEvent     *eventmodel.Event
	returnErr     error
}

func (m *mockPublisherStatus) Publish(_ context.Context, evt *eventmodel.Event) error {
	m.publishCalled = true
	m.lastEvent = evt
	return m.returnErr
}

func (m *mockPublisherStatus) Close() error { return nil }

func TestUpdatePlanningStatus_HappyPath_UpdatesStatus(t *testing.T) {
	runStore := &mockRunStorageStatus{}
	pub := &mockPublisherStatus{}
	a := &PlanningActivities{
		runStorage: runStore,
		publisher:  pub,
		log:        zaptest.NewLogger(t),
	}

	runID := bson.NewObjectID()
	err := a.updatePlanningStatus(context.Background(), UpdatePlanningStatusInput{
		PlanningRunID: runID.Hex(),
		Status:        model.PlanningStatusAnalyzing,
		TenantID:      "tenant-1",
	})

	require.NoError(t, err)
	assert.True(t, runStore.updateStatusCalled)
	assert.False(t, runStore.updateStatusErrCalled)
	assert.Equal(t, runID, runStore.lastID)
	assert.Equal(t, model.PlanningStatusAnalyzing, runStore.lastStatus)
	assert.True(t, pub.publishCalled)
	assert.Equal(t, "agent.planning.status-changed", pub.lastEvent.EventType)
}

func TestUpdatePlanningStatus_WithError_UpdatesStatusAndError(t *testing.T) {
	runStore := &mockRunStorageStatus{}
	pub := &mockPublisherStatus{}
	a := &PlanningActivities{
		runStorage: runStore,
		publisher:  pub,
		log:        zaptest.NewLogger(t),
	}

	runID := bson.NewObjectID()
	err := a.updatePlanningStatus(context.Background(), UpdatePlanningStatusInput{
		PlanningRunID: runID.Hex(),
		Status:        model.PlanningStatusFailed,
		ErrorMessage:  "LLM timeout",
		TenantID:      "tenant-1",
	})

	require.NoError(t, err)
	assert.True(t, runStore.updateStatusErrCalled)
	assert.False(t, runStore.updateStatusCalled)
	assert.Equal(t, "LLM timeout", runStore.lastErrMsg)
	assert.Equal(t, model.PlanningStatusFailed, runStore.lastStatus)
	// Failed status uses a different event type.
	assert.Equal(t, "agent.analysis.failed", pub.lastEvent.EventType)
}

func TestUpdatePlanningStatus_NilPublisher_SkipsEvent(t *testing.T) {
	runStore := &mockRunStorageStatus{}
	a := &PlanningActivities{
		runStorage: runStore,
		publisher:  nil, // no publisher configured
		log:        zaptest.NewLogger(t),
	}

	runID := bson.NewObjectID()
	err := a.updatePlanningStatus(context.Background(), UpdatePlanningStatusInput{
		PlanningRunID: runID.Hex(),
		Status:        model.PlanningStatusGenerating,
		TenantID:      "tenant-1",
	})

	require.NoError(t, err)
	assert.True(t, runStore.updateStatusCalled)
	// No panic from nil publisher — publishEvent returns early.
}

func TestUpdatePlanningStatus_StorageError_ReturnsError(t *testing.T) {
	runStore := &mockRunStorageStatus{returnErr: fmt.Errorf("db connection lost")}
	a := &PlanningActivities{
		runStorage: runStore,
		publisher:  nil,
		log:        zaptest.NewLogger(t),
	}

	runID := bson.NewObjectID()
	err := a.updatePlanningStatus(context.Background(), UpdatePlanningStatusInput{
		PlanningRunID: runID.Hex(),
		Status:        model.PlanningStatusAnalyzing,
		TenantID:      "tenant-1",
	})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "update planning run status")
}

// An empty tenant must not reach storage: mg.WithTenant would drop the filter (HERO-348).
func TestUpdatePlanningStatus_EmptyTenant_Rejected(t *testing.T) {
	runStore := &mockRunStorageStatus{}
	a := &PlanningActivities{runStorage: runStore, log: zaptest.NewLogger(t)}

	err := a.updatePlanningStatus(context.Background(), UpdatePlanningStatusInput{
		PlanningRunID: bson.NewObjectID().Hex(),
		Status:        model.PlanningStatusFailed,
	})
	require.Error(t, err)
	assert.False(t, runStore.updateStatusCalled)
	assert.False(t, runStore.updateStatusErrCalled)
}
