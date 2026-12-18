// Package service — plan_review_service_test.go contains unit tests for
// GetPlanForReview and UpdateSubtask methods of PlanReviewServiceImpl.
// RemoveSubtask and AddSubtask tests live in plan_review_mutate_test.go.
package service

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agent"
	"iamhero.dev/internal/agent/model"
	"iamhero.dev/pkg/errx"
)

// --- GetPlanForReview ---

func TestGetPlanForReview_HappyPath(t *testing.T) {
	ctx := reviewCtx()
	taskID := bson.NewObjectID()
	run := testRun(model.PlanningStatusAwaitingApproval, "wf-1")
	run.TaskID = taskID
	plan := testStoredPlan(run.ID, taskID, twoSubtasks())
	parent := testParentTask()
	parent.ID = taskID

	svc := newTestReviewService(
		&mockPlanStorage{findPlan: plan},
		&mockPlanningRunStorage{findActiveRun: run},
		&mockPlanningTaskService{task: parent},
		&mockReviewTemporalClient{},
		&mockPlanningPublisher{},
	)

	data, err := svc.GetPlanForReview(ctx, taskID)
	require.NoError(t, err)
	assert.Equal(t, plan.ID, data.StoredPlan.ID)
	assert.Equal(t, parent.Key, data.ParentTask.Key)
	assert.Equal(t, run.ID, data.PlanningRun.ID)
	assert.Equal(t, 2, len(data.StoredPlan.Plan.Subtasks))
}

func TestGetPlanForReview_NoActiveRun_ReturnsError(t *testing.T) {
	ctx := reviewCtx()

	svc := newTestReviewService(
		&mockPlanStorage{},
		&mockPlanningRunStorage{findActiveErr: agent.ErrPlanningRunNotFound},
		&mockPlanningTaskService{},
		&mockReviewTemporalClient{},
		&mockPlanningPublisher{},
	)

	_, err := svc.GetPlanForReview(ctx, bson.NewObjectID())
	require.Error(t, err)
	assert.ErrorIs(t, err, agent.ErrPlanningRunNotFound)
}

func TestGetPlanForReview_NotAwaitingApproval_ReturnsValidationError(t *testing.T) {
	ctx := reviewCtx()
	run := testRun(model.PlanningStatusAnalyzing, "wf-1")

	svc := newTestReviewService(
		&mockPlanStorage{},
		&mockPlanningRunStorage{findActiveRun: run},
		&mockPlanningTaskService{},
		&mockReviewTemporalClient{},
		&mockPlanningPublisher{},
	)

	_, err := svc.GetPlanForReview(ctx, bson.NewObjectID())
	require.Error(t, err)
	assert.True(t, requireErrxKind(err, errx.KindValidation), "expected validation error")
	assert.Contains(t, err.Error(), "not ready for review")
}

func TestGetPlanForReview_NoPlan_ReturnsError(t *testing.T) {
	ctx := reviewCtx()
	run := testRun(model.PlanningStatusAwaitingApproval, "wf-1")
	planErr := errors.New("plan not found")

	svc := newTestReviewService(
		&mockPlanStorage{findErr: planErr},
		&mockPlanningRunStorage{findActiveRun: run},
		&mockPlanningTaskService{},
		&mockReviewTemporalClient{},
		&mockPlanningPublisher{},
	)

	_, err := svc.GetPlanForReview(ctx, bson.NewObjectID())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "load plan for review")
}

// --- UpdateSubtask ---

func TestUpdateSubtask_HappyPath(t *testing.T) {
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

	newTitle := "Updated Title"
	err := svc.UpdateSubtask(ctx, plan.PlanningRunID, 1, &model.SubtaskUpdate{
		Title: &newTitle,
	})
	require.NoError(t, err)
	require.NotNil(t, planStorage.updatedPlan)
	assert.Equal(t, "Updated Title", planStorage.updatedPlan.Subtasks[0].Title)
	// Unchanged field should remain.
	assert.Equal(t, model.ComplexityLow, planStorage.updatedPlan.Subtasks[0].Complexity)
}

func TestUpdateSubtask_InvalidOrder_ReturnsNotFound(t *testing.T) {
	ctx := reviewCtx()
	run := testRun(model.PlanningStatusAwaitingApproval, "wf-1")
	plan := testStoredPlan(run.ID, run.TaskID, twoSubtasks())

	svc := newTestReviewService(
		&mockPlanStorage{findPlan: plan},
		&mockPlanningRunStorage{findByIDRun: run},
		&mockPlanningTaskService{},
		&mockReviewTemporalClient{},
		&mockPlanningPublisher{},
	)

	err := svc.UpdateSubtask(ctx, plan.PlanningRunID, 99, &model.SubtaskUpdate{})
	require.Error(t, err)
	assert.True(t, requireErrxKind(err, errx.KindNotFound), "expected not-found error")
}

func TestUpdateSubtask_NotInReviewState_ReturnsError(t *testing.T) {
	ctx := reviewCtx()
	run := testRun(model.PlanningStatusApproved, "wf-1")
	plan := testStoredPlan(run.ID, run.TaskID, twoSubtasks())

	svc := newTestReviewService(
		&mockPlanStorage{findPlan: plan},
		&mockPlanningRunStorage{findByIDRun: run},
		&mockPlanningTaskService{},
		&mockReviewTemporalClient{},
		&mockPlanningPublisher{},
	)

	newTitle := "Updated"
	err := svc.UpdateSubtask(ctx, plan.PlanningRunID, 1, &model.SubtaskUpdate{
		Title: &newTitle,
	})
	require.Error(t, err)
	assert.True(t, requireErrxKind(err, errx.KindValidation), "expected validation error")
	assert.Contains(t, err.Error(), "not in review state")
}

func TestUpdateSubtask_CircularDep_ReturnsError(t *testing.T) {
	ctx := reviewCtx()
	run := testRun(model.PlanningStatusAwaitingApproval, "wf-1")
	plan := testStoredPlan(run.ID, run.TaskID, twoSubtasks())

	svc := newTestReviewService(
		&mockPlanStorage{findPlan: plan},
		&mockPlanningRunStorage{findByIDRun: run},
		&mockPlanningTaskService{},
		&mockReviewTemporalClient{},
		&mockPlanningPublisher{},
	)

	// Make subtask 1 depend on subtask 2 (forward reference = invalid).
	circularDeps := []int{2}
	err := svc.UpdateSubtask(ctx, plan.PlanningRunID, 1, &model.SubtaskUpdate{
		DependsOn: &circularDeps,
	})
	require.Error(t, err)
	assert.True(t, requireErrxKind(err, errx.KindValidation), "expected validation error")
}
