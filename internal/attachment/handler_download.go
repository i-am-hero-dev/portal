// Package attachment — handler_download.go serves one-time download links
// (HERO-82). The token is the credential: no session or API token needed.
package attachment

import (
	"errors"
	"fmt"
	"strings"

	"github.com/gofiber/fiber/v3"
)

// downloadWithLink sends the file as an attachment. Expired → 403, already
// used → 410, unknown → 404; each with a short plain-text reason.
func (h *Handler) downloadWithLink(c fiber.Ctx) error {
	a, err := h.svc.UseDownloadLink(c.Context(), c.Params("token"))
	switch {
	case errors.Is(err, ErrDownloadUsed):
		return c.Status(fiber.StatusGone).SendString(ErrDownloadUsed.Error())
	case errors.Is(err, ErrDownloadExpired):
		return c.Status(fiber.StatusForbidden).SendString(ErrDownloadExpired.Error())
	case errors.Is(err, ErrDownloadUnknown):
		return c.Status(fiber.StatusNotFound).SendString(ErrDownloadUnknown.Error())
	case err != nil:
		return err
	}
	c.Set("Content-Type", a.ContentType)
	c.Set("X-Content-Type-Options", "nosniff")
	c.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	c.Set("Cache-Control", "no-store")
	c.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, strings.ReplaceAll(a.Name, `"`, "")))
	return c.Send(a.Data)
}
