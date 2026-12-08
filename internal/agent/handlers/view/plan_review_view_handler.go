// Package view — plan_review_view_handler.go handles SSR rendering of the
// plan review page and HTMX partial swaps for subtask edit/cancel, planning
// trigger, and planning status polling. All endpoints return HTML fragments.
package view

import (
	"strconv"

	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agent"
	"iamhero.dev/internal/agent/model"
	"iamhero.dev/internal/agent/views"
	"iamhero.dev/pkg/errx"
)

// PlanReviewViewHandler handles HTMX view rendering for plan review.
type PlanReviewViewHandler struct {
	reviewSvc   agent.PlanReviewService
	planningSvc agent.PlanningService
	log         *zap.Logger
}

// NewPlanReviewViewHandler creates a new PlanReviewViewHandler.
// planningSvc may be nil if Temporal is not configured (trigger/status
// routes will return 503 in that case).
func NewPlanReviewViewHandler(reviewSvc agent.PlanReviewService, planningSvc agent.PlanningService, log *zap.Logger) *PlanReviewViewHandler {
	return &PlanReviewViewHandler{reviewSvc: reviewSvc, planningSvc: planningSvc, log: log}
}

// RegisterRoutes registers plan review view routes.
func (h *PlanReviewViewHandler) RegisterRoutes(r fiber.Router) {
	r.Get("/tasks/:id/plan/review", h.reviewPage)
	r.Get("/tasks/:id/plan/subtasks/:order/edit", h.editForm)
	r.Get("/tasks/:id/plan/subtasks/:order/card", h.viewCard)
	r.Post("/tasks/:id/plan", h.triggerPlanning)
	r.Get("/tasks/:id/planning-status", h.planningStatus)
	r.Post("/tasks/:id/plan/:planID/approve", h.approvePlan)
	r.Post("/tasks/:id/plan/:planID/reject", h.rejectPlan)
	r.Patch("/tasks/:id/plan/:planID/subtasks/:order", h.updateSubtask)
	r.Delete("/tasks/:id/plan/:planID/subtasks/:order", h.removeSubtask)
	r.Post("/tasks/:id/plan/:planID/subtasks", h.addSubtask)
}

// reviewPage renders the full plan review page (SSR).
func (h *PlanReviewViewHandler) reviewPage(c fiber.Ctx) error {
	taskID, err := bson.ObjectIDFromHex(c.Params("id"))
	if err != nil {
		return agent.ErrInvalidTaskID
	}

	data, err := h.reviewSvc.GetPlanForReview(c.Context(), taskID)
	if err != nil {
		return err
	}

	props := views.PlanReviewPageProps{
		ParentTaskKey:   data.ParentTask.Key,
		ParentTaskTitle: data.ParentTask.Title,
		ParentTaskID:    data.ParentTask.ID,
		PlanID:          data.StoredPlan.ID.Hex(),
		PlanningRunID:   data.PlanningRun.ID.Hex(),
		Subtasks:        toSubtaskProps(data.StoredPlan.Plan.Subtasks),
	}

	return renderTempl(c, views.PlanReviewPage(props))
}

// editForm returns the inline edit form fragment for a subtask.
func (h *PlanReviewViewHandler) editForm(c fiber.Ctx) error {
	taskID, err := bson.ObjectIDFromHex(c.Params("id"))
	if err != nil {
		return agent.ErrInvalidTaskID
	}

	order, err := strconv.Atoi(c.Params("order"))
	if err != nil {
		return errx.Validation("invalid subtask order format")
	}

	data, err := h.reviewSvc.GetPlanForReview(c.Context(), taskID)
	if err != nil {
		return err
	}

	for _, st := range data.StoredPlan.Plan.Subtasks {
		if st.Order == order {
			props := toSingleSubtaskProps(st)
			return renderTempl(c, views.PlanSubtaskForm(props, data.ParentTask.ID, data.StoredPlan.ID.Hex()))
		}
	}
	return fiber.NewError(fiber.StatusNotFound, "subtask not found")
}

// viewCard returns the read-only card fragment (used by cancel edit).
func (h *PlanReviewViewHandler) viewCard(c fiber.Ctx) error {
	taskID, err := bson.ObjectIDFromHex(c.Params("id"))
	if err != nil {
		return agent.ErrInvalidTaskID
	}

	order, err := strconv.Atoi(c.Params("order"))
	if err != nil {
		return errx.Validation("invalid subtask order format")
	}

	data, err := h.reviewSvc.GetPlanForReview(c.Context(), taskID)
	if err != nil {
		return err
	}

	for _, st := range data.StoredPlan.Plan.Subtasks {
		if st.Order == order {
			props := toSingleSubtaskProps(st)
			return renderTempl(c, views.PlanSubtaskCard(props, data.ParentTask.ID, data.StoredPlan.ID.Hex()))
		}
	}
	return fiber.NewError(fiber.StatusNotFound, "subtask not found")
}

// triggerPlanning initiates planning and returns a PlanningIndicator HTML fragment.
func (h *PlanReviewViewHandler) triggerPlanning(c fiber.Ctx) error {
	if h.planningSvc == nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, "planning service not available")
	}

	taskID, err := bson.ObjectIDFromHex(c.Params("id"))
	if err != nil {
		return agent.ErrInvalidTaskID
	}

	// Read projectID from hidden input (hx-include).
	var projectID bson.ObjectID
	if raw := c.FormValue("projectID"); raw != "" {
		projectID, _ = bson.ObjectIDFromHex(raw)
	}

	run, err := h.planningSvc.TriggerPlanning(c.Context(), &model.PlanningTriggerInput{
		TaskID:    taskID,
		ProjectID: projectID,
	})
	if err != nil {
		return err
	}

	return renderTempl(c, views.PlanningIndicator(
		c.Params("id"), string(run.Status), run.SubtaskCount, 5, "",
	))
}

// planningStatus returns a re-rendered PlanningIndicator fragment for polling.
func (h *PlanReviewViewHandler) planningStatus(c fiber.Ctx) error {
	if h.planningSvc == nil {
		return fiber.NewError(fiber.StatusServiceUnavailable, "planning service not available")
	}

	taskID, err := bson.ObjectIDFromHex(c.Params("id"))
	if err != nil {
		return agent.ErrInvalidTaskID
	}

	run, err := h.planningSvc.GetPlanningStatus(c.Context(), taskID)
	if err != nil {
		return err
	}

	_, progress := statusToProgress(run.Status)
	return renderTempl(c, views.PlanningIndicator(
		c.Params("id"), string(run.Status), run.SubtaskCount, progress, run.ErrorMessage,
	))
}

func toSubtaskProps(subtasks []model.PlanSubtask) []views.PlanSubtaskProps {
	props := make([]views.PlanSubtaskProps, len(subtasks))
	for i, st := range subtasks {
		props[i] = toSingleSubtaskProps(st)
	}
	return props
}

func toSingleSubtaskProps(st model.PlanSubtask) views.PlanSubtaskProps {
	return views.PlanSubtaskProps{
		Order: st.Order, Title: st.Title, Description: st.Description,
		Complexity: string(st.Complexity), DependsOn: st.DependsOn,
		FileOwnership: st.FileOwnership, Rationale: st.Rationale,
	}
}

// statusToProgress maps a PlanningStatus to a progress percentage for the
// planning indicator. Duplicated from the API handler so that the view
// handler can render the indicator without calling the JSON endpoint.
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
