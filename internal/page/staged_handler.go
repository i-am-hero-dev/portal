package page

import (
	"github.com/gofiber/fiber/v3"

	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

func (h *Handler) registerStagedUpload(r fiber.Router) {
	r.Post("/page-uploads/:token/prepare", h.prepareStage)
	r.Post("/page-uploads/:token/complete", h.completeStage)
	r.Get("/page-uploads/:token/status", h.stageStatus)
}

func (h *Handler) prepareStage(c fiber.Ctx) error {
	var request struct {
		Name string `json:"name"`
		Size int    `json:"size"`
	}
	if err := c.Bind().JSON(&request); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid page upload metadata")
	}
	if len(request.Name) > 255 {
		return errx.Validation("page filename is too long")
	}
	url, err := h.svc.prepareStage(c.Context(), c.Params("token"), request.Name, request.Size)
	if err != nil {
		return err
	}
	c.Set(fiber.HeaderCacheControl, "no-store")
	return c.JSON(fiber.Map{"put_url": url})
}

func (h *Handler) completeStage(c fiber.Ctx) error { return h.sendStageStatus(c, true) }
func (h *Handler) stageStatus(c fiber.Ctx) error   { return h.sendStageStatus(c, false) }

func (h *Handler) sendStageStatus(c fiber.Ctx, complete bool) error {
	l, err := h.svc.readStageLink(c.Context(), c.Params("token"))
	if err != nil {
		return err
	}
	if l.Direct == nil {
		return ErrLink
	}
	if complete && l.Direct.State == "pending" {
		if h.svc.direct == nil {
			return errx.Conflict("direct page uploads are unavailable")
		}
		if !l.Direct.Deadline.After(utc.Now()) {
			return ErrLink
		}
		if err := h.svc.direct.Complete(c.Context(), pageStageInput(l)); err != nil {
			return err
		}
	}
	c.Set(fiber.HeaderCacheControl, "no-store")
	out := fiber.Map{"state": l.Direct.State}
	switch l.Direct.State {
	case "pending":
		c.Status(fiber.StatusAccepted)
	case "failed":
		out["error"] = l.Direct.Error
	case "ready":
		id := l.PageID
		if id.IsZero() {
			id = l.ID
		}
		p, err := h.svc.Get(tenant.Set(c.Context(), l.TenantID), id.Hex())
		if err != nil {
			return err
		}
		out["page"] = UploadOut{PageID: p.ID.Hex(), Title: p.Title, URL: PublicURL(h.originOf(p), p), Size: p.Size, Version: p.Version}
	}
	return c.JSON(out)
}
