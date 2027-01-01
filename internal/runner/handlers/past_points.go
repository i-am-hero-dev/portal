package handlers

import (
	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/proto"
)

// pastPoints answers a hosted review with the findings of earlier ones on its files.
func (h *Handler) pastPoints(c fiber.Ctx) error {
	if h.runs == nil {
		return runner.ErrRunNotFound
	}
	var req proto.PastPointsRequest
	if err := c.Bind().JSON(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	reply, err := h.runs.PastPoints(c.Context(), FromContext(c.Context()), c.Params("id"), &req)
	if err != nil {
		return err
	}
	return c.JSON(reply)
}
