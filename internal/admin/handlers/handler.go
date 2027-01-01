package handlers

import (
	"strings"

	"github.com/a-h/templ"
	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"

	"iamhero.dev/internal/admin"
	"iamhero.dev/internal/admin/views"
	"iamhero.dev/pkg/logctx"
)

// Handler renders the admin page.
type Handler struct {
	svc   admin.Service
	log   *zap.Logger
	owner fiber.Handler
	pages admin.PageModerator // nil: no Pages panel
}

// New builds the handler; gate is the owner check from Gate.
func New(svc admin.Service, gate fiber.Handler, log *zap.Logger) *Handler {
	return &Handler{svc: svc, owner: gate, log: log}
}

// RegisterRoutes mounts /admin on the app with the owner gate in front.
func (h *Handler) RegisterRoutes(app fiber.Router) {
	g := app.Group("/admin", h.owner)
	g.Get("", h.page)
	g.Get("/users/:id", h.user)
	g.Post("/users/:id/rate-tier", h.setRateTier)
	h.mountPages(g)
}

func (h *Handler) page(c fiber.Ctx) error {
	sum, err := h.svc.Summary(c.Context())
	if err != nil {
		return err
	}
	signups, err := h.svc.Signups(c.Context())
	if err != nil {
		return err
	}
	system, err := h.svc.System(c.Context())
	if err != nil {
		return err
	}
	q := strings.TrimSpace(c.Query("q"))
	users, err := h.svc.Users(c.Context(), q)
	if err != nil {
		return err
	}
	data := views.PageData{Summary: sum, Signups: signups, System: system, Users: users, Query: q}
	if h.pages != nil {
		pd, err := h.pagesPanel(c.Context(), "")
		if err != nil {
			return err
		}
		data.Pages, data.PagesOn = pd, true
	}
	c.Set(fiber.HeaderCacheControl, "no-store") // owner-only numbers stay out of shared caches
	c.Type("html")
	return templ.Handler(views.Page(data)).Component.Render(c.Context(), c)
}

// setRateTier switches one user between simple and advanced and answers with
// the user's updated row for htmx to swap in. A value other than the two
// levels is 422; the owner gate has already run, so nobody else gets here.
func (h *Handler) setRateTier(c fiber.Ctx) error {
	u, err := h.svc.SetRateTier(c.Context(), c.Params("id"), c.FormValue("tier"))
	if err != nil {
		return err
	}
	logctx.L(c.Context(), h.log).Info("admin changed rate level", zap.String("userID", u.ID), zap.String("tier", string(u.RateTier)))
	c.Set(fiber.HeaderCacheControl, "no-store")
	c.Type("html")
	return templ.Handler(views.UserRow(*u)).Component.Render(c.Context(), c)
}

// user shows one account. An unknown or malformed id is 404, like every other
// refusal on this page.
func (h *Handler) user(c fiber.Ctx) error {
	d, err := h.svc.User(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	c.Set(fiber.HeaderCacheControl, "no-store") // sign-up details are personal data
	c.Type("html")
	return templ.Handler(views.UserPage(views.UserPageData{User: d})).Component.Render(c.Context(), c)
}
