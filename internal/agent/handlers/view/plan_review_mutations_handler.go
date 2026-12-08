// Package view — plan_review_mutations_handler.go handles HTMX view rendering
// for plan mutation actions: approve, reject, update subtask, remove subtask,
// and add subtask. Returns HTML fragments so HTMX can swap them into the page.
// Extracted from plan_review_view_handler.go to keep files under 255 lines.
package view

import (
	"strconv"

	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agent"
	"iamhero.dev/internal/agent/model"
	"iamhero.dev/internal/agent/views"
	"iamhero.dev/pkg/errx"
)

// approvePlan approves the plan and returns the success HTML fragment.
func (h *PlanReviewViewHandler) approvePlan(c fiber.Ctx) error {
	planID, err := bson.ObjectIDFromHex(c.Params("planID"))
	if err != nil {
		return agent.ErrInvalidTaskID
	}

	result, err := h.reviewSvc.ApprovePlan(c.Context(), planID)
	if err != nil {
		return err
	}

	return renderTempl(c, views.PlanApprovalSuccess(result.ParentTaskKey, result.CreatedTaskKeys))
}

// rejectPlan rejects the plan and returns a confirmation HTML fragment.
func (h *PlanReviewViewHandler) rejectPlan(c fiber.Ctx) error {
	planID, err := bson.ObjectIDFromHex(c.Params("planID"))
	if err != nil {
		return agent.ErrInvalidTaskID
	}

	if err = h.reviewSvc.RejectPlan(c.Context(), planID); err != nil {
		return err
	}

	// Return a minimal HTML fragment indicating rejection.
	c.Set("Content-Type", "text/html; charset=utf-8")
	_, writeErr := c.WriteString(`<section class="t-panel"><div class="t-h"><b>Plan</b><span class="t-chip t-c-gray">REJECTED</span></div><p class="t-empty">The plan was discarded. Ask for a new one from the task.</p></section>`)
	return writeErr
}

// updateSubtask patches a subtask and returns the updated card HTML.
func (h *PlanReviewViewHandler) updateSubtask(c fiber.Ctx) error {
	taskID := c.Params("id")
	planID, err := bson.ObjectIDFromHex(c.Params("planID"))
	if err != nil {
		return agent.ErrInvalidTaskID
	}

	order, err := strconv.Atoi(c.Params("order"))
	if err != nil {
		return errx.Validation("invalid subtask order format")
	}

	// Parse form fields from the subtask edit form.
	title := c.FormValue("title")
	desc := c.FormValue("description")
	complexity := c.FormValue("complexity")
	update := model.SubtaskUpdate{
		Title:       &title,
		Description: &desc,
	}
	if complexity != "" {
		cmplx := model.PlanComplexity(complexity)
		update.Complexity = &cmplx
	}

	if err = h.reviewSvc.UpdateSubtask(c.Context(), planID, order, &update); err != nil {
		return err
	}

	// Return the updated card by re-fetching the subtask.
	taskObjID, _ := bson.ObjectIDFromHex(taskID)
	data, err := h.reviewSvc.GetPlanForReview(c.Context(), taskObjID)
	if err != nil {
		return err
	}
	for _, st := range data.StoredPlan.Plan.Subtasks {
		if st.Order == order {
			props := toSingleSubtaskProps(st)
			return renderTempl(c, views.PlanSubtaskCard(props, taskID, c.Params("planID")))
		}
	}
	return fiber.NewError(fiber.StatusNotFound, "subtask not found after update")
}

// removeSubtask deletes a subtask and returns an empty response
// (HTMX outerHTML swap removes the element from the page).
func (h *PlanReviewViewHandler) removeSubtask(c fiber.Ctx) error {
	planID, err := bson.ObjectIDFromHex(c.Params("planID"))
	if err != nil {
		return agent.ErrInvalidTaskID
	}

	order, err := strconv.Atoi(c.Params("order"))
	if err != nil {
		return errx.Validation("invalid subtask order format")
	}

	if err = h.reviewSvc.RemoveSubtask(c.Context(), planID, order); err != nil {
		return err
	}

	// Return empty HTML — outerHTML swap removes the card element.
	c.Set("Content-Type", "text/html; charset=utf-8")
	return c.SendString("")
}

// addSubtask adds a new subtask and returns the new card HTML fragment.
func (h *PlanReviewViewHandler) addSubtask(c fiber.Ctx) error {
	taskID := c.Params("id")
	planID, err := bson.ObjectIDFromHex(c.Params("planID"))
	if err != nil {
		return agent.ErrInvalidTaskID
	}

	subtask := model.PlanSubtask{
		Title:       c.FormValue("title", "New subtask"),
		Description: c.FormValue("description"),
	}

	if err = h.reviewSvc.AddSubtask(c.Context(), planID, &subtask); err != nil {
		return err
	}

	// Re-fetch and return the newly added subtask card.
	taskObjID, _ := bson.ObjectIDFromHex(taskID)
	data, fetchErr := h.reviewSvc.GetPlanForReview(c.Context(), taskObjID)
	if fetchErr != nil {
		return fetchErr
	}
	if len(data.StoredPlan.Plan.Subtasks) > 0 {
		last := data.StoredPlan.Plan.Subtasks[len(data.StoredPlan.Plan.Subtasks)-1]
		props := toSingleSubtaskProps(last)
		return renderTempl(c, views.PlanSubtaskCard(props, taskID, c.Params("planID")))
	}
	return fiber.NewError(fiber.StatusInternalServerError, "subtask not found after add")
}
