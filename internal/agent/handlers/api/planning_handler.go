// Package api — planning_handler.go exposes HTTP endpoints to trigger
// autonomous planning and check planning status for a task.
package api

import (
	"time"

	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agent"
	"iamhero.dev/internal/agent/model"
	"iamhero.dev/pkg/logctx"
)

// PlanningHandler handles planning API requests.
type PlanningHandler struct {
	svc agent.PlanningService
	log *zap.Logger
}

// NewPlanningHandler creates a new PlanningHandler.
func NewPlanningHandler(svc agent.PlanningService, log *zap.Logger) *PlanningHandler {
	return &PlanningHandler{svc: svc, log: log}
}

// RegisterRoutes registers planning API routes on a protected group.
func (h *PlanningHandler) RegisterRoutes(r fiber.Router) {
	r.Post("/api/v1/tasks/:id/plan", h.triggerPlanning)
	r.Get("/api/v1/tasks/:id/planning-status", h.getPlanningStatus)
}

// triggerPlanning initiates a planning workflow for a task.
// POST /api/v1/tasks/:id/plan
func (h *PlanningHandler) triggerPlanning(c fiber.Ctx) error {
	taskID, err := bson.ObjectIDFromHex(c.Params("id"))
	if err != nil {
		return agent.ErrInvalidTaskID
	}

	// Parse optional body for projectID. If not provided, the service
	// will read it from the task itself.
	var body struct {
		ProjectID string `json:"projectID"`
	}
	// Best-effort body parse — projectID is optional and may come from the task.
	if bindErr := c.Bind().JSON(&body); bindErr != nil {
		logctx.L(c.Context(), h.log).Debug("no body in trigger request, projectID will be zero", zap.Error(bindErr))
	}

	projectID, parseErr := bson.ObjectIDFromHex(body.ProjectID)
	if parseErr != nil {
		logctx.L(c.Context(), h.log).Debug("projectID not provided or invalid, using zero value", zap.String("raw", body.ProjectID))
	}

	run, err := h.svc.TriggerPlanning(c.Context(), &model.PlanningTriggerInput{
		TaskID:    taskID,
		ProjectID: projectID,
	})
	if err != nil {
		return err
	}

	return c.Status(fiber.StatusCreated).JSON(&PlanningTriggerResponse{
		PlanningRunID: run.ID.Hex(),
		Status:        string(run.Status),
		WorkflowID:    run.WorkflowID,
	})
}

// getPlanningStatus returns the current planning state for a task.
// GET /api/v1/tasks/:id/planning-status
func (h *PlanningHandler) getPlanningStatus(c fiber.Ctx) error {
	taskID, err := bson.ObjectIDFromHex(c.Params("id"))
	if err != nil {
		return agent.ErrInvalidTaskID
	}

	run, err := h.svc.GetPlanningStatus(c.Context(), taskID)
	if err != nil {
		return err
	}

	resp := &PlanningStatusResponse{
		PlanningRunID: run.ID.Hex(),
		Status:        string(run.Status),
		SubtaskCount:  run.SubtaskCount,
		ErrorMessage:  run.ErrorMessage,
		CreatedAt:     run.CreatedAt.Format(time.RFC3339),
		UpdatedAt:     run.UpdatedAt.Format(time.RFC3339),
	}
	if run.CompletedAt != nil {
		resp.CompletedAt = run.CompletedAt.Format(time.RFC3339)
	}

	// Map PlanningRun status to progress fields for the UI indicator.
	// TODO: query Temporal workflow directly for sub-step progress granularity.
	resp.CurrentStep, resp.Progress = statusToProgress(run.Status)

	return c.JSON(resp)
}

// statusToProgress maps a PlanningStatus to a human-readable step name and
// percentage for the planning indicator UI. Values are approximate; for
// sub-step granularity, query the Temporal workflow's planning_status handler.
func statusToProgress(status model.PlanningStatus) (step string, progress int) {
	switch status {
	case model.PlanningStatusQueued:
		return "initializing", 5
	case model.PlanningStatusAnalyzing:
		return "analyzing", 20
	case model.PlanningStatusGenerating:
		return "generating", 50
	case model.PlanningStatusAwaitingApproval:
		return "awaiting_approval", 90
	case model.PlanningStatusApproved:
		return "completed", 100
	case model.PlanningStatusRejected:
		return "completed", 100
	case model.PlanningStatusFailed:
		return "failed", 100
	default:
		return string(status), 0
	}
}
