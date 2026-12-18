// Package view — goals_handler.go serves the project Goals page: the PRD
// (why the project exists, its users, how it earns), its editor and history.
package view

import (
	"errors"
	"fmt"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/project"
	"iamhero.dev/internal/project/views"
)

// WithPRD enables the Goals page. Without it the routes are not registered,
// so a hub wired without PRD storage simply has no Goals page.
func (h *Handler) WithPRD(prd project.PRDService) *Handler {
	h.prd = prd
	return h
}

func (h *Handler) registerGoalsRoutes(r fiber.Router) {
	if h.prd == nil {
		return
	}
	r.Get("/projects/:id/goals", h.goals)
	r.Get("/projects/:id/goals/draft", h.draftSlot)
	r.Put("/projects/:id/goals", h.saveGoals)
	r.Post("/projects/:id/goals/draft/accept", h.acceptDraft)
	r.Post("/projects/:id/goals/draft/reject", h.rejectDraft)
}

func (h *Handler) goals(c fiber.Ctx) error {
	p, err := h.svc.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	if p.DeletedAt != nil {
		return project.ErrProjectNotFound
	}
	versions, err := h.prd.PRDVersions(c.Context(), p.ID.Hex())
	if err != nil {
		return err
	}
	d := views.NewGoalsData(p, versions, c.Query("edit") == "1")
	d.Chat = c.Query("chat") == "1" && !d.Editing
	return renderTempl(c, views.GoalsPage(d))
}

// draftSlot renders only the draft part of the page (no history diffs), for
// the refresh after each goals chat turn.
func (h *Handler) draftSlot(c fiber.Ctx) error {
	p, err := h.svc.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	if p.DeletedAt != nil {
		return project.ErrProjectNotFound
	}
	return renderTempl(c, views.GoalsDraftSlot(views.NewGoalsData(p, nil, false)))
}

// saveGoals stores a new PRD version. Errors (too long, not the owner) go
// back as 4xx and app.js shows them on top of the form.
func (h *Handler) saveGoals(c fiber.Ctx) error {
	p, err := h.prd.SavePRD(project.WithOwnerSession(c.Context()), c.Params("id"), c.FormValue("prd"), c.FormValue("reason"), c.FormValue("base"))
	if err != nil {
		return err
	}
	c.Set("HX-Redirect", fmt.Sprintf("/projects/%s/goals", p.ID.Hex()))
	return c.SendStatus(fiber.StatusOK)
}

// acceptDraft makes the proposed PRD the PRD (a new version, author = owner).
func (h *Handler) acceptDraft(c fiber.Ctx) error {
	p, err := h.prd.AcceptPRDDraft(project.WithOwnerSession(c.Context()), c.Params("id"), c.FormValue("token"))
	if err != nil {
		return draftErr(c, err)
	}
	c.Set("HX-Redirect", fmt.Sprintf("/projects/%s/goals", p.ID.Hex()))
	return c.SendStatus(fiber.StatusOK)
}

// rejectDraft drops the proposed PRD; the PRD stays as it is.
func (h *Handler) rejectDraft(c fiber.Ctx) error {
	p, err := h.prd.RejectPRDDraft(project.WithOwnerSession(c.Context()), c.Params("id"), c.FormValue("token"))
	if err != nil {
		return draftErr(c, err)
	}
	c.Set("HX-Redirect", fmt.Sprintf("/projects/%s/goals", p.ID.Hex()))
	return c.SendStatus(fiber.StatusOK)
}

// draftErr answers a failed accept or reject. When the draft changed, the
// page is told to refresh its draft slot, so the new draft is on screen
// next to the error instead of the old one.
func draftErr(c fiber.Ctx, err error) error {
	if errors.Is(err, project.ErrPRDDraftChanged) {
		c.Set("HX-Trigger", "task-changed")
	}
	return err
}
