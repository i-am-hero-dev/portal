package view

import (
	"strconv"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/views"
	"iamhero.dev/pkg/errx"
)

func (h *Handler) listSubtasks(c fiber.Ctx) error {
	parentID := c.Params("id")
	subtasks, err := h.subtaskRows(c.Context(), parentID)
	if err != nil {
		return err
	}
	return renderTempl(c, views.SubtaskSection(parentID, h.subtaskItems(c.Context(), subtasks)))
}

func (h *Handler) createSubtask(c fiber.Ctx) error {
	parentID := c.Params("id")
	input := &task.CreateInput{
		ParentTaskID: parentID,
		Title:        c.FormValue("title"),
	}
	if _, err := h.svc.Create(c.Context(), input); err != nil {
		return err
	}
	// Return updated subtask list.
	subtasks, err := h.subtaskRows(c.Context(), parentID)
	if err != nil {
		return err
	}
	return renderTempl(c, views.SubtaskSection(parentID, h.subtaskItems(c.Context(), subtasks)))
}

func (h *Handler) reorderSubtask(c fiber.Ctx) error {
	taskID := c.Params("id")
	orderStr := c.FormValue("order")
	if orderStr == "" {
		return errx.Validation("order is required")
	}
	order, pErr := strconv.Atoi(orderStr)
	if pErr != nil || order < 0 {
		return errx.Validation("order must be a non-negative integer")
	}
	if err := h.svc.ReorderSubtask(c.Context(), taskID, order); err != nil {
		return err
	}
	// Get parent to return updated subtask list.
	t, err := h.svc.GetByID(c.Context(), taskID)
	if err != nil {
		return err
	}
	if t.ParentTaskID == nil {
		return errx.Validation("task is not a subtask")
	}
	parentID := t.ParentTaskID.Hex()
	subtasks, sErr := h.subtaskRows(c.Context(), parentID)
	if sErr != nil {
		return sErr
	}
	return renderTempl(c, views.SubtaskSection(parentID, h.subtaskItems(c.Context(), subtasks)))
}

func (h *Handler) tabHistory(c fiber.Ctx) error {
	t, err := h.svc.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	reader := readerOf(c.Context(), h.names, h.log, views.HistoryPeople(t))
	return renderTempl(c, views.TaskTabsSection(views.FromModelWithHistory(t, reader), "history"))
}
