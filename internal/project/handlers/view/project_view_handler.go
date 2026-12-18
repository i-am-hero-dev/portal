// Package view provides project Templ page rendering handlers.
package view

import (
	"context"
	"fmt"
	"strconv"

	"github.com/a-h/templ"
	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"

	authmw "iamhero.dev/internal/auth/middleware"
	"iamhero.dev/internal/project"
	"iamhero.dev/internal/project/views"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
)

// Handler renders project Templ pages.
type Handler struct {
	svc project.Service
	// prd is optional; set by WithPRD to serve the Goals page.
	prd project.PRDService
	log *zap.Logger
	// keys is optional: it tells whether another tenant of the person has the
	// same project key, so creating one can warn.
	keys KeyWatcher
}

// KeyWatcher answers whether a project key is already used in another of the
// signed-in person's tenants.
type KeyWatcher interface {
	ProjectKeyElsewhere(ctx context.Context, userID, key string) (bool, error)
}

// WithKeyWatcher turns on the duplicate-key warning after creating a project.
func (h *Handler) WithKeyWatcher(k KeyWatcher) *Handler {
	h.keys = k
	return h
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
	h.registerGoalsRoutes(r)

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

	// The key is the same in two tenants of this person: say so on the page
	// they land on. The project is created either way; the check failing only
	// loses the warning.
	to := fmt.Sprintf("/projects/%s", p.ID.Hex())
	if h.sameKeyElsewhere(c, p.Key) {
		to += "?dupkey=1"
	}
	c.Set("HX-Redirect", to)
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
	return renderTempl(c, views.ProjectDetailPage(p, c.Query("dupkey") == "1"))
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

// sameKeyElsewhere reports whether another tenant of the signed-in person has
// a project with this key. Any failure is logged and counts as "no": the
// warning is a courtesy, never a reason to fail the create.
func (h *Handler) sameKeyElsewhere(c fiber.Ctx, key string) bool {
	userID := authmw.GetUserIDFromSession(c)
	if h.keys == nil || userID == "" {
		return false
	}
	dup, err := h.keys.ProjectKeyElsewhere(c.Context(), userID, key)
	if err != nil {
		h.log.Warn("duplicate project key check failed", zap.Error(err))
		return false
	}
	return dup
}
