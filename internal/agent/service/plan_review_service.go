// Package service — plan_review_service.go implements PlanReviewService
// which handles the review, edit, approve, and reject flow for plans.
package service

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	"iamhero.dev/internal/agent"
	"iamhero.dev/internal/agent/model"
	"iamhero.dev/internal/event"
	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/task"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

// Compile-time interface assertion.
var _ agent.PlanReviewService = (*PlanReviewServiceImpl)(nil)

// PlanReviewServiceImpl implements agent.PlanReviewService.
type PlanReviewServiceImpl struct {
	planStorage    agent.PlanStorage
	runStorage     agent.PlanningRunStorage
	taskSvc        task.Service
	temporalClient client.Client
	publisher      event.Publisher
	log            *zap.Logger
}

// GetPlanForReview loads the stored plan, parent task, and planning run
// for the plan review page. Requires the planning run to be in awaiting_approval.
func (s *PlanReviewServiceImpl) GetPlanForReview(ctx context.Context, taskID bson.ObjectID) (*model.PlanReviewData, error) {
	// The task lookup applies the caller's area scope: do it before the run
	// is read, so the run status of an out-of-area task cannot be probed (HERO-350).
	t, err := s.taskSvc.GetByID(ctx, taskID.Hex())
	if err != nil {
		return nil, fmt.Errorf("load parent task: %w", err)
	}

	run, err := s.runStorage.FindActiveByTaskID(ctx, taskID)
	if err != nil {
		return nil, fmt.Errorf("find active planning run: %w", err)
	}

	if run.Status != model.PlanningStatusAwaitingApproval {
		return nil, errx.Validation(fmt.Sprintf("plan is not ready for review (status: %s)", run.Status))
	}

	plan, err := s.planStorage.FindByPlanningRunID(ctx, run.ID)
	if err != nil {
		return nil, fmt.Errorf("load plan for review: %w", err)
	}

	return &model.PlanReviewData{
		StoredPlan: plan,
		ParentTask: model.TaskSummary{
			ID: t.ID.Hex(), Key: t.Key, Title: t.Title,
			Description: t.Description, Status: t.Status, Priority: t.Priority,
		},
		PlanningRun: run,
	}, nil
}

// UpdateSubtask edits a subtask in the stored plan. Only non-nil fields
// in the update are applied. Dependencies are re-validated after edit.
func (s *PlanReviewServiceImpl) UpdateSubtask(ctx context.Context, planID bson.ObjectID, order int, update *model.SubtaskUpdate) error {
	plan, err := s.loadPlanForEdit(ctx, planID)
	if err != nil {
		return err
	}

	idx := findSubtaskIndex(plan.Plan.Subtasks, order)
	if idx < 0 {
		return errx.NotFound(fmt.Sprintf("subtask with order %d not found", order))
	}

	st := &plan.Plan.Subtasks[idx]
	if update.Title != nil {
		st.Title = *update.Title
	}
	if update.Description != nil {
		st.Description = *update.Description
	}
	if update.Complexity != nil {
		st.Complexity = *update.Complexity
	}
	if update.DependsOn != nil {
		st.DependsOn = *update.DependsOn
	}

	if err = model.ValidateDependencies(plan.Plan.Subtasks); err != nil {
		return err
	}

	return s.planStorage.UpdatePlan(ctx, plan.ID, &plan.Plan)
}

// RemoveSubtask removes a subtask from the plan and reindexes remaining
// subtasks. Dependencies referencing the removed subtask are cleaned up.
// At least one subtask must remain — removing the last subtask is rejected.
func (s *PlanReviewServiceImpl) RemoveSubtask(ctx context.Context, planID bson.ObjectID, order int) error {
	plan, err := s.loadPlanForEdit(ctx, planID)
	if err != nil {
		return err
	}

	idx := findSubtaskIndex(plan.Plan.Subtasks, order)
	if idx < 0 {
		return errx.NotFound(fmt.Sprintf("subtask with order %d not found", order))
	}

	// Remove the subtask.
	plan.Plan.Subtasks = append(plan.Plan.Subtasks[:idx], plan.Plan.Subtasks[idx+1:]...)
	plan.Plan.Subtasks = reindexSubtasks(plan.Plan.Subtasks)
	plan.Plan.SubtaskCount = len(plan.Plan.Subtasks)

	// A plan must always have at least one subtask.
	if len(plan.Plan.Subtasks) == 0 {
		return errx.Validation("plan must have at least one subtask")
	}

	if err = model.ValidateDependencies(plan.Plan.Subtasks); err != nil {
		return err
	}

	return s.planStorage.UpdatePlan(ctx, plan.ID, &plan.Plan)
}

// AddSubtask appends a new subtask to the plan. Validates fields and enforces
// the max 10 limit. Title is required; complexity must be valid if provided.
func (s *PlanReviewServiceImpl) AddSubtask(ctx context.Context, planID bson.ObjectID, subtask *model.PlanSubtask) error {
	// Validate required fields before loading the plan from DB.
	if subtask.Title == "" {
		return errx.Validation("subtask title is required")
	}
	if subtask.Complexity != "" && !model.IsValidComplexity(subtask.Complexity) {
		return errx.Validation(fmt.Sprintf("invalid complexity %q", subtask.Complexity))
	}
	// Default complexity to medium if not specified.
	if subtask.Complexity == "" {
		subtask.Complexity = model.ComplexityMedium
	}

	plan, err := s.loadPlanForEdit(ctx, planID)
	if err != nil {
		return err
	}

	if len(plan.Plan.Subtasks) >= model.MaxSubtasksConst {
		return errx.Validation("maximum 10 subtasks per plan")
	}

	// Assign next order number.
	maxOrder := 0
	for _, st := range plan.Plan.Subtasks {
		if st.Order > maxOrder {
			maxOrder = st.Order
		}
	}
	subtask.Order = maxOrder + 1

	plan.Plan.Subtasks = append(plan.Plan.Subtasks, *subtask)
	plan.Plan.SubtaskCount = len(plan.Plan.Subtasks)

	if err = model.ValidateDependencies(plan.Plan.Subtasks); err != nil {
		return err
	}

	return s.planStorage.UpdatePlan(ctx, plan.ID, &plan.Plan)
}

// loadPlanForEdit loads the stored plan by planning run ID and verifies
// the associated PlanningRun is in awaiting_approval status. Edit operations
// (update, remove, add subtask) must only be allowed while the plan is under review.
func (s *PlanReviewServiceImpl) loadPlanForEdit(ctx context.Context, planID bson.ObjectID) (*model.StoredPlan, error) {
	plan, err := s.planStorage.FindByPlanningRunID(ctx, planID)
	if err != nil {
		return nil, fmt.Errorf("load plan: %w", err)
	}
	if scopeErr := ensureTaskInScope(ctx, s.taskSvc, plan.TaskID); scopeErr != nil {
		return nil, scopeErr
	}

	run, err := s.runStorage.FindByID(ctx, plan.PlanningRunID)
	if err != nil {
		return nil, fmt.Errorf("load planning run: %w", err)
	}
	if run.Status != model.PlanningStatusAwaitingApproval {
		return nil, errx.Validation("plan is not in review state")
	}

	return plan, nil
}

// findSubtaskIndex returns the slice index of the subtask with the given
// order number, or -1 if not found.
func findSubtaskIndex(subtasks []model.PlanSubtask, order int) int {
	for i, st := range subtasks {
		if st.Order == order {
			return i
		}
	}
	return -1
}

// publishEvent creates and publishes a domain event. Best-effort.
func (s *PlanReviewServiceImpl) publishEvent(ctx context.Context, eventType, tenantID string, data any) {
	evt, err := eventmodel.NewEvent(eventType, tenantID, "plan-review-service", data)
	if err != nil {
		logctx.L(ctx, s.log).Error("create event", zap.Error(err), zap.String("type", eventType))
		return
	}
	if err = s.publisher.Publish(ctx, evt); err != nil {
		logctx.L(ctx, s.log).Warn("failed to publish event", zap.Error(err), zap.String("type", eventType))
	}
}
