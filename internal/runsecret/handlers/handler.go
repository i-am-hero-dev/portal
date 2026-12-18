// Package handlers serves Project → Run secrets (HERO-166), a page of the
// browser session: neither an API token nor a runner token reaches it.
package handlers

import (
	"context"
	"fmt"
	"strings"

	"github.com/a-h/templ"
	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/runsecret/service"
	"iamhero.dev/internal/runsecret/views"
)

// Secrets is what the handler needs from the service.
type Secrets interface {
	Set(ctx context.Context, projectID, name, value string) (*service.SetResult, error)
	Clear(ctx context.Context, projectID, name string) error
	Overview(ctx context.Context, projectID string) (*service.Overview, error)
}

// Handler serves the page.
type Handler struct{ svc Secrets }

// New creates the handler.
func New(svc Secrets) *Handler { return &Handler{svc: svc} }

// RegisterRoutes registers the routes on the session group.
func (h *Handler) RegisterRoutes(r fiber.Router) {
	r.Get("/projects/:id/settings/secrets", h.page)
	r.Post("/projects/:id/settings/secrets", h.set)
	r.Post("/projects/:id/settings/secrets/:name/clear", h.clear)
}

func render(c fiber.Ctx, component templ.Component) error {
	c.Set("Content-Type", "text/html; charset=utf-8")
	// The page lists secret names of a project: keep it out of shared caches.
	c.Set("Cache-Control", "no-store")
	return component.Render(c.Context(), c)
}

func (h *Handler) page(c fiber.Ctx) error {
	o, err := h.svc.Overview(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	return render(c, views.SecretsPage(views.PageData{Overview: o}))
}

// set seals the value for the project's runners. A bad name or value is a
// 422 that app.js shows above the form; the value is never echoed back.
func (h *Handler) set(c fiber.Ctx) error {
	id, name := c.Params("id"), strings.TrimSpace(c.FormValue("name"))
	res, err := h.svc.Set(c.Context(), id, name, c.FormValue("value"))
	if err != nil {
		return err
	}
	warn := ""
	if len(res.Skipped) > 0 {
		warn = "Not sealed for " + strings.Join(res.Skipped, ", ") + ": they report no key yet. Update and restart the runner, then enter the value again; runs there that need it will fail."
	}
	return h.panel(c, id, fmt.Sprintf("%s sealed for %d runner(s).", name, res.Sealed), warn)
}

func (h *Handler) clear(c fiber.Ctx) error {
	id, name := c.Params("id"), c.Params("name")
	if err := h.svc.Clear(c.Context(), id, name); err != nil {
		return err
	}
	return h.panel(c, id, name+" removed.", "")
}

func (h *Handler) panel(c fiber.Ctx, projectID, notice, warn string) error {
	o, err := h.svc.Overview(c.Context(), projectID)
	if err != nil {
		return err
	}
	return render(c, views.SecretsPanel(views.PageData{Overview: o, Notice: notice, Warn: warn}))
}
