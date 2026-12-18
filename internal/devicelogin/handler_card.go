package devicelogin

import (
	"github.com/a-h/templ"
	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/devicelogin/views"
	"iamhero.dev/pkg/tenant"
)

// typist names who is typing a code, for the per-typist try limit. The
// person is signed in, so tries are counted per user and colleagues behind
// one NAT do not use up each other's five tries.
func typist(c fiber.Ctx) string {
	if t := tenant.Get(c.Context()); t != "" {
		return "user:" + t
	}
	return "ip:" + c.IP()
}

// ConfirmCard resolves a code typed on a signed-in device to the confirm
// card of the browser behind it, for the Access page to show in place. The
// person's own tries are counted by the caller (FindByTypedCode applies only
// the per-code limit); ErrNotFound and ErrRateLimited come back as the
// /approve code form sees them.
func (h *Handler) ConfirmCard(c fiber.Ctx, typed string) (templ.Component, error) {
	id, err := h.Service.FindByTypedCode(c.Context(), typed)
	if err != nil {
		return nil, err
	}
	r, err := h.Service.Pending(c.Context(), c.IP(), id)
	if err != nil {
		return nil, err
	}
	data, err := h.approveData(c, r)
	if err != nil {
		return nil, err
	}
	return views.ApproveCard(data), nil
}
