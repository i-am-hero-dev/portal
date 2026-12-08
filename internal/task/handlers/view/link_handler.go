// Package view — link_handler.go serves the Links panel of the task page:
// show, add one link, remove one link. Both writes go through task.Service
// Update, which validates the whole list (schemes, limits) and publishes
// task.updated like any other change.
package view

import (
	"strconv"

	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/views"
	"iamhero.dev/pkg/errx"
)

// LinkHandler renders and edits the links of a task.
type LinkHandler struct {
	taskSvc task.Service
	log     *zap.Logger
	// shared counts tasks per link key for the "≡ N tasks" action; nil
	// leaves the action out.
	shared task.LinkQueries
}

// NewLinkHandler creates the link panel handler.
func NewLinkHandler(taskSvc task.Service, log *zap.Logger) *LinkHandler {
	return &LinkHandler{taskSvc: taskSvc, log: log}
}

// WithLinkQueries enables the "tasks sharing this link" action.
func (h *LinkHandler) WithLinkQueries(q task.LinkQueries) *LinkHandler {
	h.shared = q
	return h
}

// panel builds the panel data of a task. The shared counts are decoration
// (one aggregate for all rows): a failure is logged and the panel renders
// without the action.
func (h *LinkHandler) panel(c fiber.Ctx, t *model.Task) views.LinkPanelData {
	d := views.NewLinkPanelData(t.ID.Hex(), t.Links)
	if h.shared == nil || len(t.Links) == 0 {
		return d
	}
	counts, err := h.shared.CountByLinks(c.Context(), d.LinkKeys())
	if err != nil {
		h.log.Warn("count tasks sharing links", zap.String("task", t.ID.Hex()), zap.Error(err))
		return d
	}
	return d.WithShared(counts)
}

// RegisterRoutes registers the link routes on a protected group.
func (h *LinkHandler) RegisterRoutes(r fiber.Router) {
	r.Get("/tasks/:id/links", h.show)
	r.Post("/tasks/:id/links", h.add)
	r.Delete("/tasks/:id/links/:index", h.remove)
	r.Post("/tasks/:id/links/:index/confirm", h.confirm)
}

// show renders the panel; the task page loads it lazily like attachments.
func (h *LinkHandler) show(c fiber.Ctx) error {
	t, err := h.taskSvc.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	return renderTempl(c, views.LinkPanel(h.panel(c, t)))
}

// add appends the submitted link. An invalid URL comes back as a 422 whose
// message app.js shows at the top of the form.
func (h *LinkHandler) add(c fiber.Ctx) error {
	t, err := h.taskSvc.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	links := append(append([]model.Link{}, t.Links...), model.Link{
		Kind: c.FormValue("kind"), Title: c.FormValue("title"), URL: c.FormValue("url"), Note: c.FormValue("note"),
	})
	return h.save(c, t, links)
}

// remove drops the link at :index. The "url" value must match the stored
// link, so a stale page cannot delete a different row after the list changed.
func (h *LinkHandler) remove(c fiber.Ctx) error {
	t, err := h.taskSvc.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	i, convErr := strconv.Atoi(c.Params("index"))
	if convErr != nil || i < 0 || i >= len(t.Links) || t.Links[i].URL != c.FormValue("url") {
		return errx.Validation("the link list changed; reload the page and try again")
	}
	links := append(append([]model.Link{}, t.Links[:i]...), t.Links[i+1:]...)
	return h.save(c, t, links)
}

// save replaces the list and re-renders the panel from the stored result.
func (h *LinkHandler) save(c fiber.Ctx, t *model.Task, links []model.Link) error {
	updated, err := h.taskSvc.Update(c.Context(), t.ID.Hex(), &task.UpdateInput{Links: &links})
	if err != nil {
		return err
	}
	return renderTempl(c, views.LinkPanel(h.panel(c, updated)))
}

// confirm lets agents open a vault link an agent added (HERO-274). Like
// remove, the "url" value must match the row, so a stale page cannot confirm
// a different link; the service refuses anyone but a person.
func (h *LinkHandler) confirm(c fiber.Ctx) error {
	lc, ok := h.taskSvc.(task.LinkConfirmer)
	if !ok {
		return errx.NotFound("confirming links is not available")
	}
	t, err := h.taskSvc.GetByID(c.Context(), c.Params("id"))
	if err != nil {
		return err
	}
	i, convErr := strconv.Atoi(c.Params("index"))
	if convErr != nil || i < 0 || i >= len(t.Links) || t.Links[i].URL != c.FormValue("url") {
		return errx.Validation("the link list changed; reload the page and try again")
	}
	updated, err := lc.ConfirmLink(c.Context(), t.ID.Hex(), t.Links[i].URL)
	if err != nil {
		return err
	}
	return renderTempl(c, views.LinkPanel(h.panel(c, updated)))
}
