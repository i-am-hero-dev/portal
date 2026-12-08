// Package view provides project Templ page rendering handlers.
package view

import (
	"fmt"
	"strconv"

	"github.com/a-h/templ"
	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"

	"iamhero.dev/internal/project"
	"iamhero.dev/internal/project/views"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
)

// Handler renders project Templ pages.
type Handler struct {
	svc project.Service
	log *zap.Logger
}

// New creates a new project view handler.
func New(svc project.Service, log *zap.Logger) *Handler {
	return &Handler{svc: svc, log: log}
}

// RegisterRoutes registers project view routes on a protected group.
func (h *Handler) RegisterRoutes(r fiber.Router) {
	r.Get("/projects", h.list)
	r.Get("/projects/new", h.createForm)
	r.Post("/projects", h.create)
	r.Get("/projects/:id", h.detail)
	r.Get("/projects/:id/edit", h.editForm)
	r.Put("/projects/:id", h.update)
	r.Delete("/projects/:id", h.delete)
	h.registerAreaRoutes(r)

	// Workflow settings routes (Story 3.3).
	h.RegisterWorkflowRoutes(r)
}

func renderTempl(c fiber.Ctx, component templ.Component) error {
	c.Set("Content-Type", "text/html; charset=utf-8")
	return component.Render(c.Context(), c)
}

func (h *Handler) list(c fiber.Ctx) error {
	projects, err := h.svc.List(c.Context())
	if err != nil {
		return err
	}
	return renderTempl(c, views.ProjectListPage(projects))
}

func (h *Handler) createForm(c fiber.Ctx) error {
	return renderTempl(c, views.ProjectCreatePage())
}

func (h *Handler) create(c fiber.Ctx) error {
	input := &project.CreateInput{
		Name:        c.FormValue("name"),
		Description: c.FormValue("description"),
	}

	p, err := h.svc.Create(c.Context(), input)
	if err != nil {
		return err
	}

	c.Set("HX-Redirect", fmt.Sprintf("/projects/%s", p.ID.Hex()))
	return c.SendStatus(fiber.StatusCreated)
}

func (h *Handler) detail(c fiber.Ctx) error {
	p, err := h.svc.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	if p.DeletedAt != nil {
		return project.ErrProjectNotFound
	}

	// The page shows the project whatever the focus is; the bar explains
	// when it lies outside it.
	c.SetContext(areascope.NoteOutsideFocus(c.Context(), p.Key, p.Area))
	return renderTempl(c, views.ProjectDetailPage(p))
}

func (h *Handler) editForm(c fiber.Ctx) error {
	p, err := h.svc.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	if p.DeletedAt != nil {
		return project.ErrProjectNotFound
	}
	return renderTempl(c, views.ProjectEditPage(p))
}

func (h *Handler) update(c fiber.Ctx) error {
	name := c.FormValue("name")
	desc := c.FormValue("description")
	input := &project.UpdateInput{
		Name:        &name,
		Description: &desc,
	}
	// Overview is only on the edit form; absent stays unchanged.
	if c.Request().PostArgs().Has("overview") {
		ov := c.FormValue("overview")
		input.Overview = &ov
	}
	// GTD fields are only on the edit form; absent fields stay unchanged.
	if v := c.FormValue("type"); v != "" {
		input.Type = &v
	}
	if v := c.FormValue("status"); v != "" {
		input.Status = &v
	}
	if c.Request().PostArgs().Has("area") {
		area := c.FormValue("area")
		input.Area = &area
	}
	if v := c.FormValue("reviewEveryDays"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return errx.Validation("review interval must be a number")
		}
		input.ReviewEveryDays = &n
	}

	p, err := h.svc.Update(c.Context(), c.Params("id"), input)
	if err != nil {
		return err
	}

	c.Set("HX-Redirect", fmt.Sprintf("/projects/%s", p.ID.Hex()))
	return c.SendStatus(fiber.StatusOK)
}

func (h *Handler) delete(c fiber.Ctx) error {
	if err := h.svc.Delete(c.Context(), c.Params("id")); err != nil {
		return err
	}

	c.Set("HX-Redirect", "/projects")
	return c.SendStatus(fiber.StatusOK)
}
