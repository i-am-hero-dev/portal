package handlers

import (
	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"

	"iamhero.dev/pkg/logctx"
)

// remove takes a member out of a tenant; the row leaves the page.
func (h *People) remove(c fiber.Ctx) error {
	_, userID, err := signedIn(c)
	if err != nil {
		return err
	}
	refreshList(c) // also after a refusal: then the row on the page is an old one
	if err := h.svc.Remove(c.Context(), c.Params("id"), userID, c.Params("member")); err != nil {
		return err
	}
	logctx.L(c.Context(), h.log).Info("member removed from a tenant", zap.String("tenant", c.Params("id")), zap.String("userID", c.Params("member")), zap.String("owner", userID))
	return c.SendStatus(fiber.StatusOK)
}

// leave takes the person out. The page is loaded anew: the switcher has one
// chip less, and the tenant may have been the current one.
func (h *People) leave(c fiber.Ctx) error {
	_, userID, err := signedIn(c)
	if err != nil {
		return err
	}
	refreshList(c) // also after a refusal, as above
	if err := h.svc.Leave(c.Context(), c.Params("id"), userID); err != nil {
		return err
	}
	logctx.L(c.Context(), h.log).Info("member left a tenant", zap.String("tenant", c.Params("id")), zap.String("userID", userID))
	c.Set("HX-Redirect", "/settings/tenants")
	return c.SendStatus(fiber.StatusNoContent)
}
