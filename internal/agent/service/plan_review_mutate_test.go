// Package service — plan_review_mutate_test.go contains unit tests for
// RemoveSubtask and AddSubtask methods of PlanReviewServiceImpl.
// GetPlanForReview and UpdateSubtask tests live in plan_review_service_test.go.
package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agent/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// --- RemoveSubtask ---

func TestRemoveSubtask_HappyPath_ReindexesOrders(t *testing.T) {
	ctx := reviewCtx()
	run := testRun(model.PlanningStatusAwaitingApproval, "wf-1")
	plan := testStoredPlan(run.ID, run.TaskID, threeSubtasks())

	planStorage := &mockPlanStorage{findPlan: plan}
	svc := newTestReviewService(
		planStorage,
		&mockPlanningRunStorage{findByIDRun: run},
		&mockPlanningTaskService{},
		&mockReviewTemporalClient{},
		&mockPlanningPublisher{},
	)

	// Remove the middle subtask (order=2).
	err := svc.RemoveSubtask(ctx, plan.PlanningRunID, 2)
	require.NoError(t, err)
	require.NotNil(t, planStorage.updatedPlan)
	assert.Equal(t, 2, len(planStorage.updatedPlan.Subtasks))
	assert.Equal(t, 2, planStorage.updatedPlan.SubtaskCount)
	// Verify reindexing: old order 3 becomes order 2.
	assert.Equal(t, 1, planStorage.updatedPlan.Subtasks[0].Order)
	assert.Equal(t, 2, planStorage.updatedPlan.Subtasks[1].Order)
}

func TestRemoveSubtask_RemovesDependencyRefs(t *testing.T) {
	ctx := reviewCtx()
	run := testRun(model.PlanningStatusAwaitingApproval, "wf-1")
	// Subtask 3 depends on subtask 2. Removing subtask 2 should clean the dep.
	plan := testStoredPlan(run.ID, run.TaskID, threeSubtasks())

	planStorage := &mockPlanStorage{findPlan: plan}
	svc := newTestReviewService(
		planStorage,
		&mockPlanningRunStorage{findByIDRun: run},
		&mockPlanningTaskService{},
		&mockReviewTemporalClient{},
		&mockPlanningPublisher{},
	)

	err := svc.RemoveSubtask(ctx, plan.PlanningRunID, 2)
	require.NoError(t, err)
	// After removal and reindex, subtask "Third" (now order 2) should have
	// its DependsOn cleaned of the removed order 2 reference.
	// Original: Third depended on [2]. After removing order 2, the dep is gone.
	require.Len(t, planStorage.updatedPlan.Subtasks, 2)
	assert.Empty(t, planStorage.updatedPlan.Subtasks[1].DependsOn)
}

func TestRemoveSubtask_LastSubtask_ReturnsError(t *testing.T) {
	ctx := reviewCtx()
	run := testRun(model.PlanningStatusAwaitingApproval, "wf-1")
	single := []model.PlanSubtask{
		{Order: 1, Title: "Only one", Complexity: model.ComplexityMedium},
	}
	plan := testStoredPlan(run.ID, run.TaskID, single)

	svc := newTestReviewService(
		&mockPlanStorage{findPlan: plan},
		&mockPlanningRunStorage{findByIDRun: run},
		&mockPlanningTaskService{},
		&mockReviewTemporalClient{},
		&mockPlanningPublisher{},
	)

	err := svc.RemoveSubtask(ctx, plan.PlanningRunID, 1)
	require.Error(t, err)
	assert.True(t, requireErrxKind(err, errx.KindValidation), "expected validation error")
	assert.Contains(t, err.Error(), "at least one subtask")
}

// --- AddSubtask ---

func TestAddSubtask_HappyPath(t *testing.T) {
	ctx := reviewCtx()
	run := testRun(model.PlanningStatusAwaitingApproval, "wf-1")
	plan := testStoredPlan(run.ID, run.TaskID, twoSubtasks())

	planStorage := &mockPlanStorage{findPlan: plan}
	svc := newTestReviewService(
		planStorage,
		&mockPlanningRunStorage{findByIDRun: run},
		&mockPlanningTaskService{},
		&mockReviewTemporalClient{},
		&mockPlanningPublisher{},
	)

	newSubtask := &model.PlanSubtask{
		Title:      "New subtask",
		Complexity: model.ComplexityHigh,
	}
	err := svc.AddSubtask(ctx, plan.PlanningRunID, newSubtask)
	require.NoError(t, err)
	require.NotNil(t, planStorage.updatedPlan)
	assert.Equal(t, 3, len(planStorage.updatedPlan.Subtasks))
	assert.Equal(t, 3, planStorage.updatedPlan.SubtaskCount)
	// New subtask should have order = max(existing) + 1.
	assert.Equal(t, 3, planStorage.updatedPlan.Subtasks[2].Order)
	assert.Equal(t, "New subtask", planStorage.updatedPlan.Subtasks[2].Title)
}

func TestAddSubtask_ExceedsMax_ReturnsError(t *testing.T) {
	ctx := reviewCtx()
	run := testRun(model.PlanningStatusAwaitingApproval, "wf-1")
	// Create 10 subtasks (the maximum).
	maxSubtasks := make([]model.PlanSubtask, model.MaxSubtasksConst)
	for i := range maxSubtasks {
		maxSubtasks[i] = model.PlanSubtask{
			Order: i + 1, Title: "Subtask", Complexity: model.ComplexityMedium,
		}
	}
	plan := testStoredPlan(run.ID, run.TaskID, maxSubtasks)

	svc := newTestReviewService(
		&mockPlanStorage{findPlan: plan},
		&mockPlanningRunStorage{findByIDRun: run},
		&mockPlanningTaskService{},
		&mockReviewTemporalClient{},
		&mockPlanningPublisher{},
	)

	err := svc.AddSubtask(ctx, plan.PlanningRunID, &model.PlanSubtask{
		Title: "One too many",
	})
	require.Error(t, err)
	assert.True(t, requireErrxKind(err, errx.KindValidation), "expected validation error")
	assert.Contains(t, err.Error(), "maximum 10")
}

func TestAddSubtask_EmptyTitle_ReturnsError(t *testing.T) {
	ctx := reviewCtx()

	svc := newTestReviewService(
		&mockPlanStorage{},
		&mockPlanningRunStorage{},
		&mockPlanningTaskService{},
		&mockReviewTemporalClient{},
		&mockPlanningPublisher{},
	)

	err := svc.AddSubtask(ctx, bson.NewObjectID(), &model.PlanSubtask{Title: ""})
	require.Error(t, err)
	assert.True(t, requireErrxKind(err, errx.KindValidation), "expected validation error")
	assert.Contains(t, err.Error(), "title is required")
}

func TestAddSubtask_InvalidComplexity_ReturnsError(t *testing.T) {
	ctx := reviewCtx()

	svc := newTestReviewService(
		&mockPlanStorage{},
		&mockPlanningRunStorage{},
		&mockPlanningTaskService{},
		&mockReviewTemporalClient{},
		&mockPlanningPublisher{},
	)

	err := svc.AddSubtask(ctx, bson.NewObjectID(), &model.PlanSubtask{
		Title:      "Valid title",
		Complexity: "invalid",
	})
	require.Error(t, err)
	assert.True(t, requireErrxKind(err, errx.KindValidation))
}

func TestAddSubtask_DefaultsComplexityToMedium(t *testing.T) {
	ctx := reviewCtx()
	run := testRun(model.PlanningStatusAwaitingApproval, "wf-1")
	plan := testStoredPlan(run.ID, run.TaskID, twoSubtasks())

	planStorage := &mockPlanStorage{findPlan: plan}
	svc := newTestReviewService(
		planStorage,
		&mockPlanningRunStorage{findByIDRun: run},
		&mockPlanningTaskService{task: &taskmodel.Task{}},
		&mockReviewTemporalClient{},
		&mockPlanningPublisher{},
	)

	newSubtask := &model.PlanSubtask{Title: "Default complexity"}
	err := svc.AddSubtask(ctx, plan.PlanningRunID, newSubtask)
	require.NoError(t, err)
	// The subtask should have been defaulted to medium before save.
	assert.Equal(t, model.ComplexityMedium, newSubtask.Complexity)
}
