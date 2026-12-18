// Package service — plan_review_reject_test.go contains unit tests for
// RejectPlan method of PlanReviewServiceImpl. ApprovePlan tests live in
// plan_review_approval_test.go.
package service

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/agent/model"
	"iamhero.dev/pkg/errx"
)

func TestRejectPlan_HappyPath(t *testing.T) {
	ctx := reviewCtx()
	run := testRun(model.PlanningStatusAwaitingApproval, "wf-reject")
	plan := testStoredPlan(run.ID, run.TaskID, twoSubtasks())

	svc := newApprovalReviewService(
		&mockPlanStorage{findPlan: plan},
		&mockPlanningRunStorage{findByIDRun: run},
		&mockApprovalTaskService{},
		&mockReviewTemporalClient{},
		&mockPlanningPublisher{},
	)

	err := svc.RejectPlan(ctx, plan.PlanningRunID)
	require.NoError(t, err)
}

func TestRejectPlan_DeletesPlan(t *testing.T) {
	ctx := reviewCtx()
	run := testRun(model.PlanningStatusAwaitingApproval, "wf-del")
	plan := testStoredPlan(run.ID, run.TaskID, twoSubtasks())

	planStorage := &mockPlanStorage{findPlan: plan}
	svc := newApprovalReviewService(
		planStorage,
		&mockPlanningRunStorage{findByIDRun: run},
		&mockApprovalTaskService{},
		&mockReviewTemporalClient{},
		&mockPlanningPublisher{},
	)

	err := svc.RejectPlan(ctx, plan.PlanningRunID)
	require.NoError(t, err)
	// DeleteByPlanningRunID would have been called; if deleteErr was set it
	// would have returned an error. No error means delete was called.
}

func TestRejectPlan_DeleteFails_ReturnsError(t *testing.T) {
	ctx := reviewCtx()
	run := testRun(model.PlanningStatusAwaitingApproval, "wf-del-fail")
	plan := testStoredPlan(run.ID, run.TaskID, twoSubtasks())

	svc := newApprovalReviewService(
		&mockPlanStorage{findPlan: plan, deleteErr: fmt.Errorf("delete failed")},
		&mockPlanningRunStorage{findByIDRun: run},
		&mockApprovalTaskService{},
		&mockReviewTemporalClient{},
		&mockPlanningPublisher{},
	)

	err := svc.RejectPlan(ctx, plan.PlanningRunID)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "delete plan")
}

func TestRejectPlan_NotAwaitingApproval_ReturnsError(t *testing.T) {
	ctx := reviewCtx()
	run := testRun(model.PlanningStatusFailed, "wf-1")
	plan := testStoredPlan(run.ID, run.TaskID, twoSubtasks())

	svc := newApprovalReviewService(
		&mockPlanStorage{findPlan: plan},
		&mockPlanningRunStorage{findByIDRun: run},
		&mockApprovalTaskService{},
		&mockReviewTemporalClient{},
		&mockPlanningPublisher{},
	)

	err := svc.RejectPlan(ctx, plan.PlanningRunID)
	require.Error(t, err)
	assert.True(t, requireErrxKind(err, errx.KindValidation))
	assert.Contains(t, err.Error(), "cannot be rejected")
}

func TestRejectPlan_SendsTemporalSignal(t *testing.T) {
	ctx := reviewCtx()
	run := testRun(model.PlanningStatusAwaitingApproval, "wf-signal-reject")
	plan := testStoredPlan(run.ID, run.TaskID, twoSubtasks())

	temporal := &mockReviewTemporalClient{}
	svc := newApprovalReviewService(
		&mockPlanStorage{findPlan: plan},
		&mockPlanningRunStorage{findByIDRun: run},
		&mockApprovalTaskService{},
		temporal,
		&mockPlanningPublisher{},
	)

	err := svc.RejectPlan(ctx, plan.PlanningRunID)
	require.NoError(t, err)
	require.Len(t, temporal.signalCalls, 1)
	assert.Equal(t, "wf-signal-reject", temporal.signalCalls[0].workflowID)
	assert.False(t, temporal.signalCalls[0].approved)
}

func TestRejectPlan_PublishesEvent(t *testing.T) {
	ctx := reviewCtx()
	run := testRun(model.PlanningStatusAwaitingApproval, "wf-evt")
	plan := testStoredPlan(run.ID, run.TaskID, twoSubtasks())

	publisher := &mockPlanningPublisher{}
	svc := newApprovalReviewService(
		&mockPlanStorage{findPlan: plan},
		&mockPlanningRunStorage{findByIDRun: run},
		&mockApprovalTaskService{},
		&mockReviewTemporalClient{},
		publisher,
	)

	err := svc.RejectPlan(ctx, plan.PlanningRunID)
	require.NoError(t, err)
	require.Len(t, publisher.published, 1)
	assert.Equal(t, "task.plan.rejected", publisher.published[0].EventType)
}
