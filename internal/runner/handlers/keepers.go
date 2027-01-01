package handlers

import (
	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/proto"
)

// endedRuns says which of the named runs are over, see proto.PathEndedRuns.
func (h *Handler) endedRuns(c fiber.Ctx) error {
	if h.runs == nil {
		return runner.ErrRunNotFound
	}
	var req proto.EndedRunsRequest
	if err := c.Bind().JSON(&req); err != nil || len(req.Runs) > proto.MaxEndedRuns {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	ended, err := h.runs.EndedRuns(c.Context(), FromContext(c.Context()), req.Runs)
	if err != nil {
		return err
	}
	return c.JSON(proto.EndedRunsReply{Ended: ended})
}
