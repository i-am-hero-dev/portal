package view

import (
	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/views"
	"iamhero.dev/pkg/utc"
)

// checks renders the "checked by" row: the tasks that check this one. The task is
// loaded first, so one out of reach is not found.
func (h *LinkHandler) checks(c fiber.Ctx) error {
	t, err := h.taskSvc.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	var list []*model.Task
	if h.shared != nil {
		if list, err = h.shared.ChecksOf(c.Context(), t.ID); err != nil {
			return err
		}
	}
	return renderTempl(c, views.ChecksRow(views.NewChecksView(t.ID.Hex(), list, utc.Now())))
}
