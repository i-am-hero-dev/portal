package handlers

import (
	"github.com/gofiber/fiber/v3"

	qamodel "iamhero.dev/internal/epicqa/model"
	"iamhero.dev/internal/runner"
)

// qaResult takes the result of a QA run. 422 names the fault for the walker, 409 says that
// the round is over or stale.
func (h *Handler) qaResult(c fiber.Ctx) error {
	if h.runs == nil {
		return runner.ErrRunNotFound
	}
	var res qamodel.Result
	if err := c.Bind().JSON(&res); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	if err := h.runs.QAResult(c.Context(), FromContext(c.Context()), c.Params("id"), &res); err != nil {
		return err
	}
	return c.SendStatus(fiber.StatusNoContent)
}
