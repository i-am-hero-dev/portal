package attachment

import (
	"github.com/gofiber/fiber/v3"
	"iamhero.dev/pkg/errx"
)

// HeldUploadURL is where a form asks for the upload of a held file.
const HeldUploadURL = "/attachments/direct"

func (h *Handler) prepareDirect(c fiber.Ctx) error {
	var request struct {
		Name string `json:"name"`
		Size int    `json:"size"`
	}
	if err := c.Bind().JSON(&request); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid upload metadata")
	}
	prep, err := h.svc.PrepareDirect(c.Context(), c.Params("token"), request.Name, request.Size)
	if err != nil {
		return err
	}
	c.Set(fiber.HeaderCacheControl, "no-store")
	return c.JSON(prep)
}

func (h *Handler) completeDirect(c fiber.Ctx) error { return h.sendDirectStatus(c, true) }
func (h *Handler) directStatus(c fiber.Ctx) error   { return h.sendDirectStatus(c, false) }

func (h *Handler) sendDirectStatus(c fiber.Ctx, complete bool) error {
	out, err := h.svc.DirectStatus(c.Context(), c.Params("token"), complete)
	if err != nil {
		return err
	}
	c.Set(fiber.HeaderCacheControl, "no-store")
	if out.State == "pending" {
		c.Status(fiber.StatusAccepted)
	}
	return c.JSON(out)
}

func (h *Handler) prepareTaskDirect(c fiber.Ctx) error {
	task, _, err := h.taskOID(c)
	if err != nil {
		return err
	}
	return h.prepareBrowserDirect(c, &uploadLink{TaskID: task})
}

func (h *Handler) prepareProjectDirect(c fiber.Ctx) error {
	project, err := h.projectOID(c)
	if err != nil {
		return err
	}
	return h.prepareBrowserDirect(c, &uploadLink{ProjectID: project})
}

// prepareHeldDirect starts the upload of a file for a form that is not sent yet:
// the form then sends the token (held.go).
func (h *Handler) prepareHeldDirect(c fiber.Ctx) error {
	return h.prepareBrowserDirect(c, &uploadLink{Held: true})
}

func (h *Handler) prepareBrowserDirect(c fiber.Ctx, link *uploadLink) error {
	if !h.svc.SupportsDirectUploads() {
		return errx.Conflict("direct uploads are unavailable")
	}
	var request struct {
		Name string `json:"name"`
		Size int    `json:"size"`
	}
	if err := c.Bind().JSON(&request); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "invalid upload metadata")
	}
	if request.Size <= 0 || request.Size > MaxSize {
		return ErrTooBig
	}
	token, _, err := h.svc.newLink(c.Context(), link)
	if err != nil {
		return err
	}
	prep, err := h.svc.PrepareDirect(c.Context(), token, request.Name, request.Size)
	if err != nil {
		return err
	}
	base := "/uploads/" + token
	c.Set(fiber.HeaderCacheControl, "no-store")
	out := fiber.Map{"put_url": prep.URL, "complete_url": base + "/complete", "status_url": base + "/status"}
	if link.Held {
		out["token"] = token
	}
	return c.JSON(out)
}

func (h *Handler) registerDirectLinkRoutes(r fiber.Router) {
	r.Post("/uploads/:token/prepare", h.prepareDirect)
	r.Post("/uploads/:token/complete", h.completeDirect)
	r.Get("/uploads/:token/status", h.directStatus)
}

func (h *Handler) registerDirectBrowserRoutes(r fiber.Router) {
	r.Post("/tasks/:id/attachments/direct", h.prepareTaskDirect)
	r.Post("/projects/:id/attachments/direct", h.prepareProjectDirect)
	r.Post(HeldUploadURL, h.prepareHeldDirect)
}
