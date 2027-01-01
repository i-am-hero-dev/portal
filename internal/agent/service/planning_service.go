// Package service — planning_service.go implements PlanningService which
// orchestrates the planning workflow lifecycle: tier enforcement, conflict
// detection, Temporal workflow dispatch, and event publishing.
package service

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	"iamhero.dev/internal/agent"
	"iamhero.dev/internal/agent/model"
	agenttemporal "iamhero.dev/internal/agent/temporal"
	"iamhero.dev/internal/agent/temporal/workflows"
	"iamhero.dev/internal/event"
	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/task"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Compile-time interface assertion.
var _ agent.PlanningService = (*PlanningServiceImpl)(nil)

// PlanningServiceImpl implements agent.PlanningService.
type PlanningServiceImpl struct {
	runStorage     agent.PlanningRunStorage
	tierChecker    agent.TierChecker
	taskSvc        task.Service
	temporalClient client.Client
	publisher      event.Publisher
	log            *zap.Logger
}

// TriggerPlanning validates tier, checks for active runs, creates a PlanningRun,
// starts a Temporal planning workflow, and publishes an analysis started event.
func (s *PlanningServiceImpl) TriggerPlanning(ctx context.Context, input *model.PlanningTriggerInput) (*model.PlanningRun, error) {
	tenantID := tenant.Get(ctx)

	// 1. Check subscription tier — Free tier is blocked.
	allowed, err := s.tierChecker.CanUsePlanning(ctx)
	if err != nil {
		return nil, fmt.Errorf("check planning tier: %w", err)
	}
	if !allowed {
		return nil, agent.ErrPlanningForbidden
	}

	// Load the task first: it applies the caller's area scope (an out-of-area
	// task is "not found" before anything else is read) and its project is
	// the only project the planning may use. The caller's ProjectID is never
	// trusted: the activity runs without an area scope and would load that
	// project's name and task titles into the prompt (HERO-350).
	t, err := s.taskSvc.GetByID(ctx, input.TaskID.Hex())
	if err != nil {
		if errors.Is(err, task.ErrTaskNotFound) {
			return nil, errx.NotFound("task not found")
		}
		return nil, fmt.Errorf("verify task exists: %w", err)
	}
	if !input.ProjectID.IsZero() && input.ProjectID != t.ProjectID {
		return nil, errx.Validation("projectID does not match the task's project")
	}
	input.ProjectID = t.ProjectID

	// 2. Check for active (non-terminal) PlanningRun on this task.
	_, err = s.runStorage.FindActiveByTaskID(ctx, input.TaskID)
	if err == nil {
		return nil, agent.ErrPlanningAlreadyActive
	}
	if !errors.Is(err, agent.ErrPlanningRunNotFound) {
		return nil, fmt.Errorf("check active planning run: %w", err)
	}

	// 4. Create PlanningRun in queued status.
	run := &model.PlanningRun{
		TenantID:  tenantID,
		ProjectID: input.ProjectID,
		TaskID:    input.TaskID,
		Status:    model.PlanningStatusQueued,
	}
	if err = s.runStorage.Create(ctx, run); err != nil {
		return nil, fmt.Errorf("create planning run: %w", err)
	}

	// 5. Start Temporal workflow.
	workflowID := fmt.Sprintf("planning-%s-%d", input.TaskID.Hex(), utc.Now().UnixMilli())
	_, err = s.temporalClient.ExecuteWorkflow(ctx, client.StartWorkflowOptions{
		ID:                       workflowID,
		TaskQueue:                agenttemporal.TaskQueueAgent,
		WorkflowExecutionTimeout: workflows.PlanningWorkflowTimeout,
	}, workflows.PlanningWorkflowName, workflows.PlanningWorkflowInput{
		TenantID:      tenantID,
		ProjectID:     input.ProjectID.Hex(),
		TaskID:        input.TaskID.Hex(),
		PlanningRunID: run.ID.Hex(),
	})
	if err != nil {
		// Clean up: mark the run as failed since the workflow didn't start.
		if cleanErr := s.runStorage.UpdateStatusWithError(ctx, run.ID, model.PlanningStatusFailed, err.Error()); cleanErr != nil {
			logctx.L(ctx, s.log).Error("failed to clean up planning run after workflow start failure",
				zap.Error(cleanErr),
				zap.String("runID", run.ID.Hex()),
			)
		}
		return nil, fmt.Errorf("start planning workflow: %w", err)
	}

	// 6. Update PlanningRun with the deterministic Temporal workflow ID so
	// signals (approve/reject) can address the correct workflow execution.
	// Note: wfRun.GetRunID() returns the *run* ID — we need the *workflow* ID.
	run.WorkflowID = workflowID
	if err = s.runStorage.UpdateWorkflowID(ctx, run.ID, run.WorkflowID); err != nil {
		logctx.L(ctx, s.log).Warn("failed to update workflow ID on planning run",
			zap.Error(err),
			zap.String("runID", run.ID.Hex()),
		)
	}

	// 7. Publish event.
	s.publishEvent(ctx, "agent.analysis.started", tenantID, map[string]string{
		"taskID":        input.TaskID.Hex(),
		"projectID":     input.ProjectID.Hex(),
		"planningRunID": run.ID.Hex(),
	})

	logctx.L(ctx, s.log).Info("planning triggered",
		zap.String("taskID", input.TaskID.Hex()),
		zap.String("runID", run.ID.Hex()),
		zap.String("workflowID", workflowID),
		zap.Bool("autoPlan", input.AutoPlan),
	)

	return run, nil
}

// GetPlanningStatus returns the current planning state for a task.
// Prefers the active (non-terminal) run; falls back to the most recent run.
func (s *PlanningServiceImpl) GetPlanningStatus(ctx context.Context, taskID bson.ObjectID) (*model.PlanningRun, error) {
	if err := ensureTaskInScope(ctx, s.taskSvc, taskID); err != nil {
		return nil, err
	}
	// Try active run first.
	run, err := s.runStorage.FindActiveByTaskID(ctx, taskID)
	if err == nil {
		return run, nil
	}
	if !errors.Is(err, agent.ErrPlanningRunNotFound) {
		return nil, fmt.Errorf("find active planning run: %w", err)
	}

	// Fall back to most recent (terminal) run.
	run, err = s.runStorage.FindLatestByTaskID(ctx, taskID)
	if err != nil {
		return nil, fmt.Errorf("find latest planning run: %w", err)
	}
	return run, nil
}

// publishEvent creates and publishes a domain event. Failures are logged
// but don't block the calling operation — events are best-effort.
func (s *PlanningServiceImpl) publishEvent(ctx context.Context, eventType, tenantID string, data any) {
	evt, err := eventmodel.NewEvent(eventType, tenantID, "planning-service", data)
	if err != nil {
		logctx.L(ctx, s.log).Error("create event", zap.Error(err), zap.String("type", eventType))
		return
	}
	if err = s.publisher.Publish(ctx, evt); err != nil {
		logctx.L(ctx, s.log).Warn("failed to publish event", zap.Error(err), zap.String("type", eventType))
	}
}
