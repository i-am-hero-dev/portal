// Package service — plan_review_approval.go implements the ApprovePlan and
// RejectPlan methods. Approval creates real tasks in dependency order and
// sends a Temporal signal. Rejection discards the plan.
package service

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agent/model"
	"iamhero.dev/internal/task"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// PlanApprovalSignal is the Temporal signal payload for plan approval/rejection.
// Must match the struct in the workflows package (JSON serialized by Temporal).
type PlanApprovalSignal struct {
	Approved   bool   `json:"approved"`
	ApprovedBy string `json:"approvedBy,omitempty"`
}

// planApprovalSignalName is the Temporal signal channel name.
const planApprovalSignalName = "plan_approval"

// ApprovePlan creates real tasks from the plan subtasks in dependency order,
// updates the PlanningRun status to "approved", sends a Temporal signal,
// and publishes a task.plan.approved event.
func (s *PlanReviewServiceImpl) ApprovePlan(ctx context.Context, planID bson.ObjectID) (*model.PlanApprovalResult, error) {
	plan, err := s.planStorage.FindByPlanningRunID(ctx, planID)
	if err != nil {
		return nil, fmt.Errorf("load plan for approval: %w", err)
	}

	// Get parent task for project ID and key. The lookup applies the caller's
	// area scope, so it comes before the run status is read or reported (HERO-350).
	parentTask, err := s.taskSvc.GetByID(ctx, plan.TaskID.Hex())
	if err != nil {
		return nil, fmt.Errorf("load parent task: %w", err)
	}

	run, err := s.runStorage.FindByID(ctx, plan.PlanningRunID)
	if err != nil {
		return nil, fmt.Errorf("load planning run for approval: %w", err)
	}
	if run.Status != model.PlanningStatusAwaitingApproval {
		return nil, errx.Validation(fmt.Sprintf("plan cannot be approved (status: %s)", run.Status))
	}

	// Sort subtasks in dependency order for creation.
	sorted, err := model.TopologicalSort(plan.Plan.Subtasks)
	if err != nil {
		return nil, fmt.Errorf("sort subtasks: %w", err)
	}

	// Create tasks in dependency order. Track order->taskID for dependency linking.
	// NOTE: Task creation is not transactional. If creation fails midway, some tasks
	// will already exist (orphaned). We track created IDs so the PlanningRun error
	// message records which tasks were created before failure.
	orderToTaskID := make(map[int]string, len(sorted))
	createdKeys := make([]string, 0, len(sorted))

	for _, st := range sorted {
		created, createErr := s.taskSvc.Create(ctx, &task.CreateInput{
			ProjectID:    parentTask.ProjectID.Hex(),
			ParentTaskID: parentTask.ID.Hex(),
			Title:        st.Title,
			Description:  st.Description,
			Type:         "feature",
			Priority:     complexityToPriority(st.Complexity),
		})
		if createErr != nil {
			logctx.L(ctx, s.log).Error("failed to create subtask",
				zap.Error(createErr),
				zap.Int("order", st.Order),
				zap.String("title", st.Title),
				zap.Strings("createdSoFar", createdKeys),
			)
			// Mark the run as failed with details about the partial creation so
			// the user knows which tasks were already created.
			failMsg := fmt.Sprintf("partial creation failure at subtask %d: %d tasks created (%v) before error: %s",
				st.Order, len(createdKeys), createdKeys, createErr.Error())
			if statusErr := s.runStorage.UpdateStatusWithError(ctx, run.ID, model.PlanningStatusFailed, failMsg); statusErr != nil {
				logctx.L(ctx, s.log).Error("failed to mark planning run as failed after partial creation",
					zap.Error(statusErr),
					zap.String("runID", run.ID.Hex()),
				)
			}
			return nil, fmt.Errorf("create subtask %d (partial: %d created): %w", st.Order, len(createdKeys), createErr)
		}

		orderToTaskID[st.Order] = created.ID.Hex()
		createdKeys = append(createdKeys, created.Key)

		// Set dependencies via BlockedBy update.
		if len(st.DependsOn) > 0 {
			blockedBy := make([]string, 0, len(st.DependsOn))
			for _, dep := range st.DependsOn {
				if depID, ok := orderToTaskID[dep]; ok {
					blockedBy = append(blockedBy, depID)
				}
			}
			if len(blockedBy) > 0 {
				if _, updateErr := s.taskSvc.Update(ctx, created.ID.Hex(), &task.UpdateInput{
					BlockedBy: blockedBy,
				}); updateErr != nil {
					logctx.L(ctx, s.log).Warn("failed to set task dependencies",
						zap.Error(updateErr),
						zap.String("taskKey", created.Key),
					)
				}
			}
		}
	}

	// Update PlanningRun status.
	if setErr := s.runStorage.SetCompleted(ctx, run.ID, model.PlanningStatusApproved, len(createdKeys)); setErr != nil {
		logctx.L(ctx, s.log).Error("failed to set planning run approved", zap.Error(setErr))
	}

	// Send Temporal signal to unblock the waiting workflow.
	s.sendApprovalSignal(ctx, run.WorkflowID, true)

	// Publish event.
	tenantID := tenant.Get(ctx)
	s.publishEvent(ctx, "task.plan.approved", tenantID, map[string]any{
		"parentTaskKey": parentTask.Key,
		"subtaskKeys":   createdKeys,
		"planningRunID": run.ID.Hex(),
		"subtaskCount":  len(createdKeys),
	})

	logctx.L(ctx, s.log).Info("plan approved",
		zap.String("parentTaskKey", parentTask.Key),
		zap.Int("subtaskCount", len(createdKeys)),
	)

	return &model.PlanApprovalResult{
		CreatedTaskKeys: createdKeys,
		ParentTaskKey:   parentTask.Key,
		SubtaskCount:    len(createdKeys),
	}, nil
}

// RejectPlan discards the plan, updates PlanningRun to "rejected", and
// sends a Temporal signal to unblock the workflow.
func (s *PlanReviewServiceImpl) RejectPlan(ctx context.Context, planID bson.ObjectID) error {
	plan, err := s.planStorage.FindByPlanningRunID(ctx, planID)
	if err != nil {
		return fmt.Errorf("load plan for rejection: %w", err)
	}
	if scopeErr := ensureTaskInScope(ctx, s.taskSvc, plan.TaskID); scopeErr != nil {
		return scopeErr
	}

	run, err := s.runStorage.FindByID(ctx, plan.PlanningRunID)
	if err != nil {
		return fmt.Errorf("load planning run for rejection: %w", err)
	}
	if run.Status != model.PlanningStatusAwaitingApproval {
		return errx.Validation(fmt.Sprintf("plan cannot be rejected (status: %s)", run.Status))
	}

	// Delete the stored plan.
	if delErr := s.planStorage.DeleteByPlanningRunID(ctx, run.ID); delErr != nil {
		return fmt.Errorf("delete plan: %w", delErr)
	}

	// Update PlanningRun status.
	if statusErr := s.runStorage.UpdateStatus(ctx, run.ID, model.PlanningStatusRejected); statusErr != nil {
		logctx.L(ctx, s.log).Error("failed to set planning run rejected", zap.Error(statusErr))
	}

	// Send Temporal signal.
	s.sendApprovalSignal(ctx, run.WorkflowID, false)

	tenantID := tenant.Get(ctx)
	s.publishEvent(ctx, "task.plan.rejected", tenantID, map[string]string{
		"planningRunID": run.ID.Hex(),
	})

	logctx.L(ctx, s.log).Info("plan rejected", zap.String("planningRunID", run.ID.Hex()))
	return nil
}

// sendApprovalSignal sends a Temporal signal to unblock the planning workflow.
// Best-effort: failures are logged but don't fail the operation.
func (s *PlanReviewServiceImpl) sendApprovalSignal(ctx context.Context, workflowID string, approved bool) {
	if s.temporalClient == nil || workflowID == "" {
		return
	}
	err := s.temporalClient.SignalWorkflow(ctx, workflowID, "", planApprovalSignalName, PlanApprovalSignal{
		Approved: approved,
	})
	if err != nil {
		logctx.L(ctx, s.log).Warn("failed to send approval signal",
			zap.Error(err),
			zap.String("workflowID", workflowID),
			zap.Bool("approved", approved),
		)
	}
}
