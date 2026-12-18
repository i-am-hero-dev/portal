// Package api — task_extras_handler.go exposes tag and description-history endpoints.
package api

import (
	"time"

	"github.com/gofiber/fiber/v3"
)

// setTag handles POST /api/v1/tasks/:id/tags — adds a tag or replaces its value.
func (h *Handler) setTag(c fiber.Ctx) error {
	var req SetTagRequest
	if err := c.Bind().JSON(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
	}
	t, err := h.svc.SetTag(c.Context(), c.Params("id"), req.Key, req.Value)
	if err != nil {
		return err
	}
	return c.JSON(DataResponse{Data: toResponse(t)})
}

// removeTag handles DELETE /api/v1/tasks/:id/tags/<key>[?value=v]; the key
// may be nested ("errands/hardware"), so it is the wildcard rest of the
// path. With ?value only that value goes, else every value of the key.
func (h *Handler) removeTag(c fiber.Ctx) error {
	ref := c.Params("*")
	if v := c.Query("value"); v != "" {
		ref += ":" + v
	}
	t, err := h.svc.RemoveTag(c.Context(), c.Params("id"), ref)
	if err != nil {
		return err
	}
	return c.JSON(DataResponse{Data: toResponse(t)})
}

// descriptionHistory handles GET /api/v1/tasks/:id/description-history.
func (h *Handler) descriptionHistory(c fiber.Ctx) error {
	changes, err := h.svc.DescriptionHistory(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	return c.JSON(DescriptionHistoryResponse{Data: changes})
}

// ClaimRequest is the body of POST /api/v1/tasks/:id/claim.
type ClaimRequest struct {
	// TTLMinutes is the lease length (default 30, max 1440).
	TTLMinutes int `json:"ttlMinutes"`
}

// claim handles POST /api/v1/tasks/:id/claim (409 while another actor holds it).
func (h *Handler) claim(c fiber.Ctx) error {
	var req ClaimRequest
	if len(c.Body()) > 0 {
		if err := c.Bind().JSON(&req); err != nil {
			return fiber.NewError(fiber.StatusBadRequest, "invalid request body")
		}
	}
	t, err := h.svc.Claim(c.Context(), c.Params("id"), time.Duration(req.TTLMinutes)*time.Minute)
	if err != nil {
		return err
	}
	return c.JSON(DataResponse{Data: toResponse(t)})
}

// release handles DELETE /api/v1/tasks/:id/claim.
func (h *Handler) release(c fiber.Ctx) error {
	t, err := h.svc.Release(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	return c.JSON(DataResponse{Data: toResponse(t)})
}
