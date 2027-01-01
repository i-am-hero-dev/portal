package handlers

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/remerge"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// Resolutions gives resolution jobs to machines.
type Resolutions interface {
	Lease(ctx context.Context, rn *model.Runner, wait time.Duration) (*remerge.Job, error)
	Report(ctx context.Context, rn *model.Runner, id string, r *proto.ResolutionReport) error
}

// SetResolutions turns the endpoints of resolution jobs on. Call it before
// RegisterPublicRoutes.
func (h *Handler) SetResolutions(s Resolutions) { h.resolutions = s }

func (h *Handler) registerResolutionAPI(api fiber.Router) {
	if h.resolutions == nil {
		return
	}
	api.Post("/resolutions/lease", h.leaseResolution)
	api.Post("/resolutions/:id/report", h.reportResolution)
}

func (h *Handler) leaseResolution(c fiber.Ctx) error {
	j, err := h.resolutions.Lease(c.Context(), FromContext(c.Context()), h.leaseWait)
	if errors.Is(err, remerge.ErrNoJob) {
		return c.SendStatus(fiber.StatusNoContent)
	}
	if err != nil {
		return fmt.Errorf("lease a resolution job: %w", err)
	}
	return c.JSON(proto.ResolutionJob{ID: j.ID.Hex(), Lease: j.Lease, Repo: j.Repo, SHA: j.SHA})
}

func (h *Handler) reportResolution(c fiber.Ctx) error {
	var in proto.ResolutionReport
	if err := c.Bind().JSON(&in); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	if err := h.resolutions.Report(c.Context(), FromContext(c.Context()), c.Params("id"), &in); err != nil {
		return err
	}
	return c.SendStatus(fiber.StatusNoContent)
}
