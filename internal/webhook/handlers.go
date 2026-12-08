// Package webhook — handlers.go: the settings page (session only) and the
// public inbound endpoint.
package webhook

import (
	"errors"

	"github.com/a-h/templ"
	"github.com/gofiber/fiber/v3"

	"iamhero.dev/pkg/errx"
)

// Handler serves /settings/webhooks. These paths are outside the API-token
// allowlist, so only a browser session can create or delete webhooks.
type Handler struct{ svc *Service }

// NewHandler creates the handler.
func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

// RegisterRoutes registers the settings routes on the protected group.
func (h *Handler) RegisterRoutes(r fiber.Router) {
	r.Get("/settings/webhooks", h.page)
	r.Post("/settings/webhooks/out", h.createSub)
	r.Post("/settings/webhooks/out/:id/test", h.testSub)
	r.Delete("/settings/webhooks/out/:id", h.deleteSub)
	r.Post("/settings/webhooks/in", h.createHook)
	r.Delete("/settings/webhooks/in/:id", h.deleteHook)
}

// RegisterPublicRoutes registers the inbound endpoint (no login: the token
// in the URL is the credential).
func (h *Handler) RegisterPublicRoutes(r fiber.Router) {
	r.Post("/hooks/in/:token", h.receive)
}

func render(c fiber.Ctx, comp templ.Component) error {
	c.Set("Content-Type", "text/html; charset=utf-8")
	return comp.Render(c.Context(), c)
}

// panel re-renders the page body with an optional one-time secret/URL or error.
func (h *Handler) panel(c fiber.Ctx, data PageData) error { //nolint:gocritic // small page model, copied once per request
	subs, err := h.svc.ListSubscriptions(c.Context())
	if err != nil {
		return err
	}
	hooks, err := h.svc.ListHooks(c.Context())
	if err != nil {
		return err
	}
	data.Subs, data.Hooks, data.Events = subs, hooks, KnownEvents
	data.BaseURL = c.BaseURL()
	if c.Get("HX-Request") == "true" {
		return render(c, Panel(data))
	}
	return render(c, Page(data))
}

func (h *Handler) page(c fiber.Ctx) error { return h.panel(c, PageData{}) }

// userError shows validation problems inline; other errors propagate.
func (h *Handler) userError(c fiber.Ctx, err error) error {
	var de *errx.Error
	if errors.As(err, &de) && (de.Kind() == errx.KindValidation || de.Kind() == errx.KindNotFound) {
		return h.panel(c, PageData{Error: de.Error()})
	}
	return err
}

func (h *Handler) createSub(c fiber.Ctx) error {
	raw := c.Request().PostArgs().PeekMulti("events")
	events := make([]string, 0, len(raw))
	for _, v := range raw {
		events = append(events, string(v))
	}
	sub, secret, err := h.svc.CreateSubscription(c.Context(), c.FormValue("name"), c.FormValue("url"), events)
	if err != nil {
		return h.userError(c, err)
	}
	return h.panel(c, PageData{NewSecret: secret, NewSecretFor: sub.Name})
}

func (h *Handler) testSub(c fiber.Ctx) error {
	sub, err := h.svc.SendTest(c.Context(), c.Params("id"))
	if err != nil {
		return h.userError(c, err)
	}
	return h.panel(c, PageData{Notice: "Test sent to " + sub.Name + ": " + sub.LastStatus})
}

func (h *Handler) deleteSub(c fiber.Ctx) error {
	if err := h.svc.DeleteSubscription(c.Context(), c.Params("id")); err != nil {
		return h.userError(c, err)
	}
	return h.panel(c, PageData{})
}

func (h *Handler) createHook(c fiber.Ctx) error {
	hook, token, secret, err := h.svc.CreateHook(c.Context(), c.FormValue("name"))
	if err != nil {
		return h.userError(c, err)
	}
	return h.panel(c, PageData{NewHookURL: c.BaseURL() + "/hooks/in/" + token, NewHookSecret: secret, NewSecretFor: hook.Name})
}

func (h *Handler) deleteHook(c fiber.Ctx) error {
	if err := h.svc.DeleteHook(c.Context(), c.Params("id")); err != nil {
		return h.userError(c, err)
	}
	return h.panel(c, PageData{})
}

// receive handles POST /hooks/in/:token: 202 on capture, 404 for an unknown
// token, 401 for a missing or wrong signature, 413/422 for bad payloads.
func (h *Handler) receive(c fiber.Ctx) error {
	if len(c.Body()) > MaxInboundBody {
		return c.SendStatus(fiber.StatusRequestEntityTooLarge)
	}
	if err := h.svc.Receive(c.Context(), c.Params("token"), c.Body(), c.Get(fiber.HeaderContentType), c.Get("X-Iamhero-Signature"), c.Get(TimestampHeader)); err != nil {
		return err
	}
	return c.SendStatus(fiber.StatusAccepted)
}
