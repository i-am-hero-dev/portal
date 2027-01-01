// Package api — plan_review_handler.go handles plan review API requests:
// get plan, update/add/remove subtasks, approve, and reject.
package api

import (
	"strconv"

	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agent"
	"iamhero.dev/internal/agent/model"
	"iamhero.dev/pkg/errx"
)

// PlanReviewHandler handles plan review API requests.
type PlanReviewHandler struct {
	svc agent.PlanReviewService
	log *zap.Logger
}

// NewPlanReviewHandler creates a new PlanReviewHandler.
func NewPlanReviewHandler(svc agent.PlanReviewService, log *zap.Logger) *PlanReviewHandler {
	return &PlanReviewHandler{svc: svc, log: log}
}

// RegisterRoutes registers plan review API routes.
func (h *PlanReviewHandler) RegisterRoutes(r fiber.Router) {
	r.Get("/api/v1/tasks/:id/plan", h.getPlan)
	r.Patch("/api/v1/tasks/:id/plan/subtasks/:order", h.updateSubtask)
	r.Delete("/api/v1/tasks/:id/plan/subtasks/:order", h.removeSubtask)
	r.Post("/api/v1/tasks/:id/plan/subtasks", h.addSubtask)
	r.Post("/api/v1/tasks/:id/plan/approve", h.approvePlan)
	r.Post("/api/v1/tasks/:id/plan/reject", h.rejectPlan)
}

// getPlan returns the plan review data for a task.
func (h *PlanReviewHandler) getPlan(c fiber.Ctx) error {
	taskID, err := bson.ObjectIDFromHex(c.Params("id"))
	if err != nil {
		return agent.ErrInvalidTaskID
	}

	data, err := h.svc.GetPlanForReview(c.Context(), taskID)
	if err != nil {
		return err
	}

	subtasks := make([]SubtaskResponse, len(data.StoredPlan.Plan.Subtasks))
	for i, st := range data.StoredPlan.Plan.Subtasks {
		subtasks[i] = SubtaskResponse{
			Order: st.Order, Title: st.Title, Description: st.Description,
			Complexity: string(st.Complexity), DependsOn: st.DependsOn,
			FileOwnership: st.FileOwnership, Rationale: st.Rationale,
		}
	}

	return c.JSON(&PlanReviewResponse{
		ParentTask: PlanTaskResponse{
			ID: data.ParentTask.ID, Key: data.ParentTask.Key,
			Title: data.ParentTask.Title, Status: data.ParentTask.Status,
			Priority: data.ParentTask.Priority,
		},
		Subtasks:      subtasks,
		Status:        string(data.PlanningRun.Status),
		PlanningRunID: data.PlanningRun.ID.Hex(),
		PlanID:        data.StoredPlan.ID.Hex(),
	})
}

// updateSubtask patches a subtask in the plan.
func (h *PlanReviewHandler) updateSubtask(c fiber.Ctx) error {
	planID, err := bson.ObjectIDFromHex(c.Params("id"))
	if err != nil {
		return agent.ErrInvalidTaskID
	}

	order, err := strconv.Atoi(c.Params("order"))
	if err != nil {
		return errx.Validation("invalid subtask order format")
	}

	var update model.SubtaskUpdate
	if err = c.Bind().JSON(&update); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}

	if err = h.svc.UpdateSubtask(c.Context(), planID, order, &update); err != nil {
		return err
	}
	return c.JSON(&PlanMutationResponse{OK: true})
}

// removeSubtask deletes a subtask from the plan.
func (h *PlanReviewHandler) removeSubtask(c fiber.Ctx) error {
	planID, err := bson.ObjectIDFromHex(c.Params("id"))
	if err != nil {
		return agent.ErrInvalidTaskID
	}

	order, err := strconv.Atoi(c.Params("order"))
	if err != nil {
		return errx.Validation("invalid subtask order format")
	}

	if err = h.svc.RemoveSubtask(c.Context(), planID, order); err != nil {
		return err
	}
	return c.JSON(&PlanMutationResponse{OK: true})
}

// addSubtask appends a new subtask to the plan.
func (h *PlanReviewHandler) addSubtask(c fiber.Ctx) error {
	planID, err := bson.ObjectIDFromHex(c.Params("id"))
	if err != nil {
		return agent.ErrInvalidTaskID
	}

	var subtask model.PlanSubtask
	if err = c.Bind().JSON(&subtask); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}

	if err = h.svc.AddSubtask(c.Context(), planID, &subtask); err != nil {
		return err
	}
	return c.Status(fiber.StatusCreated).JSON(&PlanMutationResponse{OK: true})
}

// approvePlan approves the plan and creates real tasks.
func (h *PlanReviewHandler) approvePlan(c fiber.Ctx) error {
	planID, err := bson.ObjectIDFromHex(c.Params("id"))
	if err != nil {
		return agent.ErrInvalidTaskID
	}

	result, err := h.svc.ApprovePlan(c.Context(), planID)
	if err != nil {
		return err
	}

	return c.JSON(&PlanApprovalResponse{
		CreatedTaskKeys: result.CreatedTaskKeys,
		ParentTaskKey:   result.ParentTaskKey,
		SubtaskCount:    result.SubtaskCount,
	})
}

// rejectPlan rejects and discards the plan.
func (h *PlanReviewHandler) rejectPlan(c fiber.Ctx) error {
	planID, err := bson.ObjectIDFromHex(c.Params("id"))
	if err != nil {
		return agent.ErrInvalidTaskID
	}

	if err = h.svc.RejectPlan(c.Context(), planID); err != nil {
		return err
	}
	return c.JSON(&PlanMutationResponse{OK: true})
}
