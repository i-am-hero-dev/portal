package service

import (
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/agent/model"
	"iamhero.dev/internal/task"
	"iamhero.dev/pkg/areascope"
)

// A plan of a task outside the token's areas looks missing: the task
// lookup (scoped by the task storage) fails before anything is deleted.
func TestRejectPlan_TaskOutsideScope_NotFound(t *testing.T) {
	ctx := areascope.With(reviewCtx(), &areascope.Scope{Areas: []string{"Work"}})
	run := testRun(model.PlanningStatusAwaitingApproval, "wf-scope")
	plan := testStoredPlan(run.ID, run.TaskID, twoSubtasks())
	tasks := &mockApprovalTaskService{}
	tasks.err = task.ErrTaskNotFound

	svc := newApprovalReviewService(
		&mockPlanStorage{findPlan: plan},
		&mockPlanningRunStorage{findByIDRun: run},
		tasks,
		&mockReviewTemporalClient{},
		&mockPlanningPublisher{},
	)

	err := svc.RejectPlan(ctx, plan.PlanningRunID)
	require.ErrorIs(t, err, task.ErrTaskNotFound)
}
