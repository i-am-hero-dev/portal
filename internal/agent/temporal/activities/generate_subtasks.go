// Package activities — generate_subtasks.go stores the generated plan in
// MongoDB and updates the PlanningRun status to awaiting_approval.
// Subtasks are NOT created as real tasks — that happens on approval (Story 7-3).
package activities

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/temporal"
	"go.uber.org/zap"

	"iamhero.dev/internal/agent/model"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// GenerateSubtasksActivityName is the registered Temporal activity name.
const GenerateSubtasksActivityName = "agent.generate-subtasks"

// GenerateSubtasksInput holds the parameters for plan storage.
type GenerateSubtasksInput struct {
	TenantID      string              `json:"tenantID"`
	ProjectID     string              `json:"projectID"`
	TaskID        string              `json:"taskID"`
	PlanningRunID string              `json:"planningRunID"`
	Plan          model.GeneratedPlan `json:"plan"`
}

// GenerateSubtasksOutput holds the result of plan storage.
type GenerateSubtasksOutput struct {
	SubtaskCount int           `json:"subtaskCount"`
	PlanID       bson.ObjectID `json:"planID"`
}

// generateSubtasks stores the plan and updates PlanningRun status.
func (a *PlanningActivities) generateSubtasks(
	ctx context.Context, input GenerateSubtasksInput, //nolint:gocritic // Temporal activity input must be value type
) (*GenerateSubtasksOutput, error) {
	// Activities run outside any HTTP request, so the tenant the storage layer
	// filters by must be put into the context from the workflow input.
	// An empty tenant would drop the tenant filter in storage: refuse before
	// tenant.Set (HERO-264).
	if input.TenantID == "" {
		return nil, temporal.NewNonRetryableApplicationError("missing tenant", "BadInput", nil)
	}
	ctx = tenant.Set(ctx, input.TenantID)
	if len(input.Plan.Subtasks) == 0 {
		return nil, fmt.Errorf("cannot store empty plan")
	}

	projectID, err := bson.ObjectIDFromHex(input.ProjectID)
	if err != nil {
		return nil, fmt.Errorf("parse project ID: %w", err)
	}
	taskID, err := bson.ObjectIDFromHex(input.TaskID)
	if err != nil {
		return nil, fmt.Errorf("parse task ID: %w", err)
	}
	runID, err := bson.ObjectIDFromHex(input.PlanningRunID)
	if err != nil {
		return nil, fmt.Errorf("parse planning run ID: %w", err)
	}

	// 1. Store plan in MongoDB for review.
	// Delete-before-insert ensures idempotency on Temporal retry — if a previous
	// attempt already saved a plan for this run, we replace it rather than duplicate.
	if err = a.planStorage.DeleteByPlanningRunID(ctx, runID); err != nil {
		return nil, fmt.Errorf("delete existing plan for idempotency: %w", err)
	}

	storedPlan := &model.StoredPlan{
		TenantID:      input.TenantID,
		ProjectID:     projectID,
		TaskID:        taskID,
		PlanningRunID: runID,
		Plan:          input.Plan,
	}
	if err = a.planStorage.SavePlan(ctx, storedPlan); err != nil {
		return nil, fmt.Errorf("save plan: %w", err)
	}

	// 2. Update PlanningRun: status → awaiting_approval, set subtask count.
	if err = a.runStorage.SetCompleted(ctx, runID, model.PlanningStatusAwaitingApproval, len(input.Plan.Subtasks)); err != nil {
		logctx.L(ctx, a.log).Error("failed to update planning run status",
			zap.Error(err),
			zap.String("planningRunID", input.PlanningRunID),
		)
		return nil, fmt.Errorf("update planning run: %w", err)
	}

	logctx.L(ctx, a.log).Info("plan stored for review",
		zap.String("planID", storedPlan.ID.Hex()),
		zap.String("planningRunID", input.PlanningRunID),
		zap.Int("subtaskCount", len(input.Plan.Subtasks)),
	)

	return &GenerateSubtasksOutput{
		SubtaskCount: len(input.Plan.Subtasks),
		PlanID:       storedPlan.ID,
	}, nil
}
