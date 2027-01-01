// Package web — peek.go serves the task detail panel shown beside a list on
// wide screens (the third column of docs/mockups/terminal.html).
package web

import (
	"github.com/gofiber/fiber/v3"

	taskviews "iamhero.dev/internal/task/views"
)

// peek renders the detail panel: its head (peekHead) and the existing task
// side sheet (/tasks/:id/sheet: schedule, activity, agent, sessions, assistant), which loads
// into it. A click on a list row fetches this into #t-detail instead of leaving
// the list; the full page stays one link away.
func (h *Handler) peek(c fiber.Ctx) error {
	row, item, err := h.peekTask(c)
	if err != nil {
		return err
	}
	return render(c, PeekPanel(row, item))
}

// peekHead renders the task's own values in the panel (title, project and the
// inline editors of status, type and priority). The panel asks for it again
// when the task changes.
func (h *Handler) peekHead(c fiber.Ctx) error {
	row, item, err := h.peekTask(c)
	if err != nil {
		return err
	}
	return render(c, PeekHead(row, item))
}

// peekTask reads what the panel shows: the task, its project's name and the
// state of its agent. The panel follows j and k in a list, so it does not read
// the whole task list for that.
func (h *Handler) peekTask(c fiber.Ctx) (TaskRow, taskviews.TaskItem, error) {
	t, err := h.tasks.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return TaskRow{}, taskviews.TaskItem{}, err
	}
	p, err := h.projects.GetByID(c.Context(), t.ProjectID.Hex())
	if err != nil {
		return TaskRow{}, taskviews.TaskItem{}, err
	}
	row := []TaskRow{{ID: t.ID.Hex(), Key: t.Key, ProjectName: p.Name, Status: t.WorkStatus()}}
	h.addLiveness(c.Context(), row)
	h.addHolds(c.Context(), row)
	item := taskviews.FromModel(t)
	item.Waits, item.Hold = row[0].Waits, row[0].held
	return row[0], item, nil
}
