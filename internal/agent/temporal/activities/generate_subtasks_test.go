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
	"iamhero.dev/pkg/utc"
)

// --- inline mocks for generate_subtasks tests ---

// mockPlanStorageGen tracks calls to SavePlan and DeleteByPlanningRunID.
type mockPlanStorageGen struct {
	stubPlanStorage
	saveCalled   bool
	deleteCalled bool
	savedPlan    *model.StoredPlan
	deleteRunID  bson.ObjectID
	saveErr      error
	deleteErr    error
}

func (m *mockPlanStorageGen) SavePlan(_ context.Context, plan *model.StoredPlan) error {
	m.saveCalled = true
	m.savedPlan = plan
	return m.saveErr
}

func (m *mockPlanStorageGen) DeleteByPlanningRunID(_ context.Context, runID bson.ObjectID) error {
	m.deleteCalled = true
	m.deleteRunID = runID
	return m.deleteErr
}

// mockRunStorageGen tracks SetCompleted calls.
type mockRunStorageGen struct {
	stubPlanningRunStorage
	setCompletedCalled bool
	lastRunID          bson.ObjectID
	lastStatus         model.PlanningStatus
	lastSubtaskCount   int
	returnErr          error
}

func (m *mockRunStorageGen) SetCompleted(_ context.Context, id bson.ObjectID, status model.PlanningStatus, count int) error {
	m.setCompletedCalled = true
	m.lastRunID = id
	m.lastStatus = status
	m.lastSubtaskCount = count
	return m.returnErr
}

// validPlan returns a GeneratedPlan with two subtasks for testing.
func validPlan() model.GeneratedPlan {
	return model.GeneratedPlan{
		TaskID:       "task-1",
		SubtaskCount: 2,
		Subtasks: []model.PlanSubtask{
			{Order: 1, Title: "Setup models", Description: "Create data models", Complexity: model.ComplexityLow},
			{Order: 2, Title: "Add API", Description: "Add REST endpoints", Complexity: model.ComplexityMedium, DependsOn: []int{1}},
		},
		TotalComplexity: "medium",
		EstimatedEffort: "4 hours",
		GeneratedAt:     utc.Now(),
	}
}

func validInput() GenerateSubtasksInput {
	return GenerateSubtasksInput{
		TenantID:      "tenant-1",
		ProjectID:     bson.NewObjectID().Hex(),
		TaskID:        bson.NewObjectID().Hex(),
		PlanningRunID: bson.NewObjectID().Hex(),
		Plan:          validPlan(),
	}
}

func TestGenerateSubtasks_HappyPath_StoresPlanAndUpdatesRun(t *testing.T) {
	planStore := &mockPlanStorageGen{}
	runStore := &mockRunStorageGen{}
	a := &PlanningActivities{
		planStorage: planStore,
		runStorage:  runStore,
		log:         zaptest.NewLogger(t),
	}

	input := validInput()
	out, err := a.generateSubtasks(context.Background(), input)

	require.NoError(t, err)
	require.NotNil(t, out)
	assert.Equal(t, 2, out.SubtaskCount)

	// Plan was deleted-then-saved (idempotency pattern).
	assert.True(t, planStore.deleteCalled)
	assert.True(t, planStore.saveCalled)
	assert.Equal(t, input.TenantID, planStore.savedPlan.TenantID)

	// Run status set to awaiting_approval.
	assert.True(t, runStore.setCompletedCalled)
	assert.Equal(t, model.PlanningStatusAwaitingApproval, runStore.lastStatus)
	assert.Equal(t, 2, runStore.lastSubtaskCount)
}

func TestGenerateSubtasks_EmptyPlan_ReturnsError(t *testing.T) {
	a := &PlanningActivities{
		log: zaptest.NewLogger(t),
	}

	input := validInput()
	input.Plan.Subtasks = nil // empty plan

	out, err := a.generateSubtasks(context.Background(), input)

	require.Error(t, err)
	assert.Nil(t, out)
	assert.Contains(t, err.Error(), "cannot store empty plan")
}

func TestGenerateSubtasks_DeleteBeforeInsert_Idempotent(t *testing.T) {
	planStore := &mockPlanStorageGen{}
	runStore := &mockRunStorageGen{}
	a := &PlanningActivities{
		planStorage: planStore,
		runStorage:  runStore,
		log:         zaptest.NewLogger(t),
	}

	input := validInput()

	// First call.
	_, err := a.generateSubtasks(context.Background(), input)
	require.NoError(t, err)
	assert.True(t, planStore.deleteCalled, "delete should be called before save")

	// Verify delete was called with the correct run ID.
	runID, parseErr := bson.ObjectIDFromHex(input.PlanningRunID)
	require.NoError(t, parseErr)
	assert.Equal(t, runID, planStore.deleteRunID)
}

func TestGenerateSubtasks_SavePlanError_ReturnsError(t *testing.T) {
	planStore := &mockPlanStorageGen{saveErr: fmt.Errorf("write concern error")}
	a := &PlanningActivities{
		planStorage: planStore,
		runStorage:  &mockRunStorageGen{},
		log:         zaptest.NewLogger(t),
	}

	out, err := a.generateSubtasks(context.Background(), validInput())

	require.Error(t, err)
	assert.Nil(t, out)
	assert.Contains(t, err.Error(), "save plan")
}

func TestGenerateSubtasks_SetCompletedError_ReturnsError(t *testing.T) {
	runStore := &mockRunStorageGen{returnErr: fmt.Errorf("db timeout")}
	a := &PlanningActivities{
		planStorage: &mockPlanStorageGen{},
		runStorage:  runStore,
		log:         zaptest.NewLogger(t),
	}

	out, err := a.generateSubtasks(context.Background(), validInput())

	require.Error(t, err)
	assert.Nil(t, out)
	assert.Contains(t, err.Error(), "update planning run")
}

// An empty tenant must not reach storage: mg.WithTenant would drop the filter (HERO-264).
func TestGenerateSubtasks_EmptyTenant_Rejected(t *testing.T) {
	planStore := &mockPlanStorageGen{}
	a := &PlanningActivities{planStorage: planStore, runStorage: &mockRunStorageGen{}, log: zaptest.NewLogger(t)}
	input := validInput()
	input.TenantID = ""

	out, err := a.generateSubtasks(context.Background(), input)
	require.Error(t, err)
	assert.Nil(t, out)
	assert.False(t, planStore.saveCalled)
}
