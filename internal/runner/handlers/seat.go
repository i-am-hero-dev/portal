package handlers

import (
	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/runner/views"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/areascope"
)

// seatPerson is who may take over and choose a computer; "" for a token and
// for a sign-in limited to some areas, which the service refuses.
func seatPerson(c fiber.Ctx) string {
	if areascope.From(c.Context()) != nil {
		return ""
	}
	return actor.Person(c.Context())
}

// setSeat is "This is my computer" in a runner's row.
func (h *Handler) setSeat(c fiber.Ctx) error {
	if err := h.ownPageOnly(c); err != nil {
		return err
	}
	if err := h.svc.SetSeat(c.Context(), c.Params("id")); err != nil {
		return err
	}
	var d views.PageData
	if err := h.data(c, &d); err != nil {
		return err
	}
	return renderHTML(c, views.RunnersPanel(d))
}
