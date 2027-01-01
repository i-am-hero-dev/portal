package handlers

import (
	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/useragent"
)

// dangerChoice reads danger mode from a form, with where it came from for the
// audit. Turning it on needs proof that our own page sent it, like an approval.
func (h *Handler) dangerChoice(c fiber.Ctx) (model.DangerChoice, error) {
	d := model.DangerChoice{Value: c.FormValue("danger"), IP: c.IP(), Device: useragent.Label(c.Get(fiber.HeaderUserAgent))}
	switch d.Value {
	case "", model.DangerOff:
		return d, nil
	case model.DangerOn:
		return d, h.ownPageOnly(c)
	}
	return d, errx.Validation("unknown danger mode choice " + d.Value)
}
