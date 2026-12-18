package handlers

import (
	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/views"
)

// SessionHandler serves the "agent sessions" panel of the project page.
type SessionHandler struct {
	svc      agentevent.ProjectSessions
	projects agentevent.ProjectResolver
}

// NewSessions creates the handler.
func NewSessions(svc agentevent.ProjectSessions, projects agentevent.ProjectResolver) *SessionHandler {
	return &SessionHandler{svc: svc, projects: projects}
}

// RegisterRoutes registers the panel on the protected group.
func (h *SessionHandler) RegisterRoutes(r fiber.Router) {
	r.Get("/projects/:id/agent-sessions", h.show)
}

func (h *SessionHandler) show(c fiber.Ctx) error {
	pid, err := projectID(c)
	if err != nil {
		return err
	}
	return h.render(c, pid)
}

func (h *SessionHandler) render(c fiber.Ctx, pid string) error {
	list, err := h.svc.ListProjectSessions(c.Context(), pid)
	if err != nil {
		return err
	}
	p, err := h.projects.GetByID(c.Context(), pid)
	if err != nil {
		return err
	}
	c.Set("Content-Type", "text/html; charset=utf-8")
	v := views.SessionsView{ProjectID: pid, ProjectKey: p.Key, Sessions: list}
	return views.Sessions(v).Render(c.Context(), c.Response().BodyWriter())
}
